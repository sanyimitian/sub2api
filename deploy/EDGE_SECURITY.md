# Edge and HTTP Ingress Security

Codebot supports long-lived SSE and WebSocket requests. Protect request ingress
and individual socket operations without imposing a fixed timeout on the entire
response. Healthy generations can remain open while an upstream is thinking.

## Application defaults

- `server.max_header_bytes: 65536` limits HTTP/1 request headers to 64 KiB;
  Go maps it to the corresponding HTTP/2 header-list limit.
- `server.read_header_timeout: 10` bounds slow-header attacks. It does not
  limit request processing or response streaming.
- `server.max_request_body_size: 268435456` is the absolute 256 MiB safety net.
- `gateway.max_body_size: 268435456` remains available to multimodal, Gemini,
  image, video, and batch-image endpoints.
- `gateway.text_max_body_size: 33554432` limits the known pure-text
  `/embeddings` and `/alpha/search` endpoints to 32 MiB.
- `gateway.request_body_memory_budget_bytes` shares one buffering budget
  across gateway routes and aliases. When it is set in neither the config file
  nor `GATEWAY_REQUEST_BODY_MEMORY_BUDGET_BYTES`, startup sizes it to a quarter
  of the process memory limit (the smallest of physical memory, the cgroup
  limit and `GOMEMLIMIT`), never below 1 GiB, and logs the chosen value. Any
  explicit value is used as-is (`0` disables the budget). Chunk allocations, the
  contiguous body copy, decompressed output, JSON normalization, and a Zstd
  decoder reservation are charged before allocation. Each phase releases the
  intermediate allocations it no longer references: chunks after assembly,
  compressed input and decoder workspace after decoding, and owned input after
  normalization. The final body allocation stays charged until the handler
  returns, including throughout a long SSE response. A preread buffer that may
  still be referenced by middleware stays charged alongside a normalized copy.
  Exhaustion returns 503 with `Retry-After`; a single-request
  size violation remains 413. Set this budget to fit the instance's memory,
  leaving headroom for connections, conversion state, caches and GC. This is
  conservative ingress accounting, not a hard bound on total heap or RSS.
- Compressed request output is capped at 64 MiB, with overflow rejected rather
  than truncated. Zstd additionally has an 8 MiB window cap and one decoder
  worker per request.
- `gateway.request_body_read_timeout_seconds: 120` bounds a stalled body read;
  `gateway.downstream_write_timeout_seconds: 120` bounds each write/flush.
  Successful operations clear their deadline, so upstream thinking does not
  consume a whole-response time budget. Zero disables the corresponding limit.
- `gateway.max_line_size: 524288000` preserves the 500 MiB SSE line default
  required by large base64 4K images, image-generation output and multi-image
  responses. Upgrading does not silently lower this compatibility limit.
  `sse_event_max_bytes: 0` inherits that cap for each complete event and
  `sse_event_max_lines: 4096` also bounds streams of short lines without a blank
  delimiter. `sse_queue_max_bytes: 8388608` bounds queued payload bytes; a line
  larger than 8 MiB can occupy the queue alone, up to the line/event cap.
  The consumer's current line and producer's scanner/read buffer are additional
  bounded storage. The 8 MiB queue budget does not reduce the maximum size of
  one image frame. Lower line/event limits only when the supported models and
  output sizes fit them. Explicit event byte/line settings also apply to Grok
  billing-ping and client-tool prefilters.
- Detached HTTP upstream attempts may continue collecting late billing usage
  after client cancellation, but only for a finite drain window. The window
  follows the stream data interval timeout (180 seconds by default). OpenAI
  image API-key/OAuth forwarding uses the image timeout (900 seconds by
  default); Grok media retains the general drain timeout. Incoming pings do not
  restart the window.
  This replaces the previously unlimited post-disconnect drain: when the
  window expires, the attempt is cancelled and only usage observed before
  cancellation is available for settlement. Final usage arriving later may be
  lost even if the provider continues generating and charging. Disabling the
  stream idle timeout does not disable this drain safety limit (180 seconds;
  OpenAI image API-key/OAuth forwarding retains a 900-second fallback).
- H2C defaults to 50 concurrent streams per connection, a 2 MiB connection
  upload window, and a 512 KiB stream upload window.
- Invalid credential abuse is limited in process by trusted client IP (IPv6
  `/64`): 120 failures per 60 seconds followed by a 60-second block. This is a
  per-instance safety net; multi-instance enforcement still belongs at the
  load balancer, CDN, or WAF.

Do not replace these controls with a single application-wide request semaphore:
an SSE request may legitimately occupy it for many minutes. Apply connection
and unauthenticated request controls at the edge; authenticated user/API-key
concurrency and buffered request bytes remain the application's responsibility.

Compatibility session caches (digest sessions, Responses continuation bindings
and Anthropic digest bindings) each have fixed limits of 16,384 entries and
32 MiB of accounted storage, including 512 bytes of bookkeeping per entry.
These limits are not currently configurable. The least recently used entry is
evicted when either limit is reached, even if its TTL has not expired; a TTL is
therefore not a guarantee that a continuation binding remains available. Active
expiry scans run at most once a minute while the cache is nonempty, and shutdown
stops cleanup. Monitor 503 body-budget rejections, response-too-large errors,
allocation rate, retained heap after GC, goroutine counts, usage-worker queues
and database connection waits when tuning capacity. Notification queues may
skip best-effort messages on overload or shutdown and log a dropped count;
committed-charge persistence is not dropped by that notification policy.
When the platform-quota flusher is disabled, its quota mirror update now runs
inside the usage task with a separate five-second database deadline. Failures
remain counted and logged for reconciliation; this path has no durable automatic
retry. The main charge is committed idempotently before this mirror update.
With the default `gateway.usage_record.overflow_policy: sync`, a full usage
queue executes the task in the submitting handler. Database latency can
therefore delay usage submission and handler completion by up to the separate
five-second quota persistence attempt, in addition to the other usage work.
The configured worker count is not a hard global limit on database concurrency.

## Sizing the request-body budget

Size `request_body_memory_budget_bytes` for the final body allocations retained
by all active requests, plus peak workspace for requests currently being read,
decoded or normalized. Streaming duration increases the number of retained
bodies even after their upload has finished. The budget is not just the number
of simultaneous uploads, and releasing an allocation's charge does not force Go
to reclaim that unreachable memory immediately.

For example, 200 long-lived streams retaining 4 MiB each account for about
800 MiB before new uploads and decoding. Another 32 concurrent Zstd decoders
can reserve 256 MiB of window space alone, exceeding a 1 GiB budget (the
auto-sized value on instances with 4 GiB or less) before their input/output
buffers are counted. Increase the budget for such a workload only with
sufficient instance memory, or reduce concurrency/request sizes. Deployments
that copied the old example config pin `request_body_memory_budget_bytes:
1073741824`; remove that line to use auto-sizing. Leave separate memory headroom for SSE frames (which may be larger than
the queue budget), conversion state, caches, connections and GC. Setting the
budget to `0` disables ingress memory admission rather than limiting RSS.

Legacy Read tool-call completion still validates the growing JSON argument
prefix. Incremental storage removes repeated prefix allocations, but validation
CPU can remain quadratic for large arguments delivered in many small deltas.
Measure this separately from allocation savings; cumulative bytes allocated in
benchmarks are not retained heap or RSS.

## 新用户注册密码

用户自行设置的新注册密码至少需要 6 个字符，且同时包含英文大写字母、小写字母和数字；允许特殊字符。普通邮箱注册、第三方登录后的本地账号创建与已验证邮箱补全注册共用服务端校验，前端同步提示并拦截提交。弱密码会在验证码消费、账号创建和待注册会话变更前被拒绝。现有账号登录及第三方登录自动生成的内部密码不受此注册规则影响。

## Trusted client IPs

所有来源地址解析均受 `server.trusted_proxies`（可信代理列表）约束。未配置或显式配置为空时，只使用直接连接地址；启用旧版兼容开关也不能跳过此校验。反向代理部署升级前必须配置实际连接应用的代理地址，否则多个客户端会按同一个代理地址统计与限流。

标准 `X-Forwarded-For`（代理链）和 `X-Real-IP`（实际来源地址）使用 Gin 的可信代理链，从最近一跳向前解析到首个不可信地址。`CF-Connecting-IP`（Cloudflare 客户端地址）不再自动优先于反向代理写入的标准头。

`security.trust_forwarded_ip_for_api_key_acl`（自定义来源头开关）保留现有设置入口：开启后，仅当连接来自可信代理时，才按 `security.forwarded_client_ip_headers`（自定义来源头列表）依次尝试额外请求头。名单必须只包含代理会覆盖的头；例如使用 Cloudflare 时，可显式配置 `CF-Connecting-IP`，同时限制源站只能由 Cloudflare 访问。自定义头中的地址链也从最近一跳向前解析，不会跳过不可信的内网地址。关闭开关后，仅使用标准可信代理链。

自定义头列表最多 16 项，头名不区分大小写。列表和开关可从管理设置动态更新，同一个请求使用一致快照；可信代理列表修改需要重启应用。设置加载失败时使用标准可信代理模式。

同机反代、应用直接监听宿主机的配置示例：

```yaml
server:
  trusted_proxies:
    - 127.0.0.1/32
    - ::1/128
```

宿主机 Nginx 连接 Docker 映射端口时，应用看到的直接来源可能是 Docker 网桥网关，应配置实际网关的单个地址，不能将整个内网或所有地址加入可信名单。以下 `172.19.0.1` 仅为示例，上线前必须按实际主网络网关替换：

```yaml
server:
  trusted_proxies:
    - 172.19.0.1/32
security:
  trust_forwarded_ip_for_api_key_acl: false
  forwarded_client_ip_headers: []
```

多网络容器还必须保持主网络网关稳定。评测叠加配置
`docker-compose.benchmark.yml` 将应用连接评测网络的 `gw_priority`（网关优先级）
设为 -1，低于主网络默认的 0，防止增加评测网络后宿主机反代的来源变成另一个网关。
此配置需要 Docker Engine 28+、Compose 2.33.1+；`priority`（网络连接顺序）不能替代它。
自定义部署也应让主网络的网关优先级高于所有附加网络。

排查时，对照 `docker inspect <应用容器名>` 的 `NetworkSettings.Networks`（容器网络）
中各网络的 `Gateway`（网关）和 `GwPriority`（网关优先级），以及应用访问日志中的
`client_ip`（客户端地址）。若记录为附加网络网关，而可信列表只有主网关，应修正网络
优先级，并保持可信列表与实际反代入口一致。使用环境变量配置时，可在 `.env` 中设置
`SERVER_TRUSTED_PROXIES=<实际主网关>/32`。

已有部署必须将网络修改合入实际使用的 Compose（容器编排）文件，使用原有项目名、
全部叠加配置和环境文件重新创建应用容器；只替换应用镜像或重启旧容器不会生效。
发布后通过域名发起请求，确认新增访问日志和使用记录包含真实来源地址。
已经保存为网关地址的历史记录不会自动恢复。

面向宿主机反代的 Docker 端口应绑定回环地址，例如 `127.0.0.1:3000:8080`，关闭公网直连后端。Nginx 应覆盖标准来源头并清除未经校验的 CDN 头；自定义头也必须覆盖或清除，不能原样传入应用。

普通密码登录限制每个真实来源每分钟 20 次；普通登录与第三方绑定密码登录共用每个邮箱每分钟 10 次的计数，邮箱按忽略大小写和首尾空白的形式归一化，使用摘要作为 Redis（共享计数缓存）键。每次有效格式的密码登录都计数，不查询账号是否存在；超过次数返回 429（请求过多），携带 `Retry-After`（等待秒数）。窗口结束后可再次登录，缓存故障时拒绝登录，防止绕过。分布式节点共享邮箱计数；邮箱限制也可能被恶意消耗，因此它只是与来源限制配合的一层防护，不能代替独立密码和第二步验证。

升级不会使已经泄露的密码或令牌失效。受影响账号必须通过正式改密流程撤销旧登录会话，再轮换接口令牌。

## Nginx baseline

Define shared zones in the `http` block. Tune rates to measured legitimate
traffic; the values below are conservative starting points, not universal
capacity targets.

```nginx
limit_conn_zone $binary_remote_addr zone=sub2api_conn:20m;
limit_req_zone  $binary_remote_addr zone=sub2api_auth:20m rate=5r/s;
limit_req_zone  $binary_remote_addr zone=sub2api_api:40m rate=30r/s;
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl http2;
    server_name api.example.com;

    client_header_timeout 10s;
    client_body_timeout 150s;
    client_max_body_size 256m;
    large_client_header_buffers 4 16k;
    limit_conn sub2api_conn 40;

    location ^~ /api/v1/auth/ {
        limit_req zone=sub2api_auth burst=10 nodelay;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header CF-Connecting-IP "";
        proxy_set_header True-Client-IP "";
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_pass http://127.0.0.1:8080;
    }

    location ~ ^/(v1/)?(embeddings|alpha/search)$ {
        client_max_body_size 32m;
        limit_req zone=sub2api_api burst=60 nodelay;
        proxy_pass http://127.0.0.1:8080;
    }

    location / {
        limit_req zone=sub2api_api burst=60 nodelay;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header CF-Connecting-IP "";
        proxy_set_header True-Client-IP "";
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_read_timeout 1800s;
        proxy_send_timeout 1800s;
        proxy_pass http://127.0.0.1:8080;
    }
}
```

`client_body_timeout` bounds the gap between two successive reads from the
client body, not the total duration of an upload. Keep it above
`gateway.request_body_read_timeout_seconds` (120 seconds by default) so the
application reaches its own read deadline first and returns the structured 408.
A deployment that deliberately sets a shorter proxy timeout will not reach
that response: the edge proxy closes the request first and may return an
opaque error to the client.

If Nginx gzip is enabled in the `http` block, keep `text/event-stream` out of
`gzip_types` and do not use `gzip_types *` for Codebot. The
`proxy_buffering off` setting above prevents proxy buffering, but it does not
disable the gzip response filter. Use an explicit list for ordinary responses:

```nginx
gzip on;
gzip_types text/plain text/css application/json application/javascript application/xml image/svg+xml;
```

If a shared global configuration cannot exclude SSE by content type, set
`gzip off;` in the locations serving streaming API routes. This leaves gzip
available for the web UI and static assets.

Do not use an incoming `$http_x_forwarded_for` value unless Nginx real-IP
processing is restricted to explicit trusted proxy CIDRs.

## Caddy and CDN

The bundled `deploy/Caddyfile` sets a 64 KiB header limit, a 10-second header
timeout, a 256 MiB absolute body limit, and overwrites forwarded addresses from
the TCP peer. It is therefore a direct-to-Caddy baseline. Do not use its
`{remote_host}` forwarding lines unchanged behind a CDN: all clients would be
attributed to a CDN egress address, collapsing rejection aggregation and the
invalid-auth limiter onto unrelated users.

The bundled Caddy configuration leaves `flush_interval` unset so Caddy can
automatically flush `text/event-stream` responses while still propagating
client cancellation upstream. Do not set it globally: positive values can add
streaming latency, while Caddy 2.6.2's special `-1` mode also causes
reverse-proxied requests to continue after clients disconnect. The
configuration uses an explicit response content-type list for compression. Do
not replace that list with `text/*` or the shorthand `encode gzip zstd`: both
match `text/event-stream` and can buffer SSE until the response ends. Keep
streaming responses uncompressed while retaining compression for the web UI,
JSON, and static assets.

For a CDN deployment, first firewall the origin so only current CDN egress
CIDRs can connect. Then configure those exact ranges as Caddy trusted proxies
and derive upstream headers from Caddy's parsed `{client_ip}`. For example:

```caddyfile
{
	servers {
		trusted_proxies static 192.0.2.0/24 2001:db8:1234::/48
		trusted_proxies_strict
		client_ip_headers CF-Connecting-IP X-Forwarded-For
	}
}

api.example.com {
	reverse_proxy 127.0.0.1:8080 {
		header_up X-Real-IP {client_ip}
		header_up X-Forwarded-For {client_ip}
	}
}
```

Replace the documentation ranges with the CDN's published, automatically
maintained egress ranges. `CF-Connecting-IP` is safe here only because direct
origin access is blocked and Caddy trusts only those TCP peers. Configure
Codebot `server.trusted_proxies` with the Caddy address/private subnet so the
application accepts only Caddy's rewritten headers.

Caddy core does not provide a general request-rate limiter; use a trusted
CDN/WAF, a supported rate-limit module, or host firewall controls.

At a CDN/WAF, configure connection limits, header/body limits, bot challenges,
and per-IP/ASN rates before traffic reaches the origin. Allow origin ingress
only from CDN egress CIDRs or a private load balancer. Keep the application port
off the public Internet.

## DDoS boundary

Application checks reduce amplification after a connection reaches Go. They
cannot absorb volumetric attacks, TLS floods, bandwidth saturation, or a large
distributed source set. Those require upstream network capacity, CDN/WAF
filtering, provider firewall rules, and origin isolation. Avoid high-cardinality
metrics or per-request database security logs during rejection storms.
