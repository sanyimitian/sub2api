"""Native Gemini evaluation; keep upstream output limits and exclude thoughts from grading."""
from __future__ import annotations

import re
from urllib.parse import quote, urlsplit, urlunsplit

from transport import RequestFailure, ResponsesClient, normalize_url


def endpoint(base_url: str, model: str) -> str:
    u = urlsplit(normalize_url(base_url))
    path = u.path.rstrip("/")
    # The shared form and local group targets use /v1. Preserve proxy prefixes.
    if path.endswith("/v1"):
        path = path[:-3] + "/v1beta"
    elif not path.endswith("/v1beta"):
        path += "/v1beta"
    model = model.removeprefix("models/")
    if not model or model in (".", "..") or any(c in model for c in "/\\?#"):
        raise RequestFailure("Gemini 模型名称格式不正确", 400, code="request_error")
    return urlunsplit((u.scheme, u.netloc, path + "/models/" + quote(model, safe="") + ":generateContent", "", ""))


def thinking_config(model: str, effort: str) -> dict:
    name = model.lower().removeprefix("models/")
    # Relay aliases carrying a tier select it upstream; do not send conflicting settings.
    if name.endswith(("-minimal", "-low", "-medium", "-high", "-xhigh", "-max", "-tiered")):
        return {}
    if name.startswith("gemini-2.5-"):
        maximum = 32768 if "pro" in name else 24576
        return {"thinkingBudget": {"low": 1024, "medium": 8192, "high": maximum, "xhigh": maximum}[effort]}
    version = re.match(r"gemini-(\d+)(?:\.\d+)?-", name)
    if version and int(version[1]) < 3:
        return {}
    level = effort
    if level == "xhigh" and not name.startswith(("gemini-4-neon", "gemini-4-hydrogen")):
        level = "high"
    if level == "medium" and name.startswith("gemini-3-pro"):
        level = "high"  # Gemini 3 Pro supports low/high only.
    return {"thinkingLevel": level}


def request_body(payload: dict) -> dict:
    body = {"contents": [{"role": "user", "parts": [{"text": item["content"]}]}
                         for item in payload["input"]]}
    if payload.get("instructions"):
        body["systemInstruction"] = {"parts": [{"text": payload["instructions"]}]}
    thinking = thinking_config(payload["model"], payload["reasoning"]["effort"])
    if thinking:
        body["generationConfig"] = {"thinkingConfig": thinking}
    # Do not inject maxOutputTokens: the upstream model owns its output capacity.
    return body


class GeminiClient(ResponsesClient):
    def generate(self, base_url: str, key: str, payload: dict, *, group_id: int | None = None) -> dict:
        body = request_body(payload)
        data = self.post_json(endpoint(base_url, payload["model"]), key, body,
                              group_id=group_id, auth_header="x-goog-api-key")
        return self.response(data, payload["model"])

    @staticmethod
    def response(data: dict, model: str) -> dict:
        result = {"status": "failed", "model": data.get("modelVersion") or model,
                  "output": [], "gemini_response": data}
        usage = data.get("usageMetadata")
        if isinstance(usage, dict):
            def tokens(name):
                value = usage.get(name)
                return value if type(value) is int and value >= 0 else 0
            inputs = tokens("promptTokenCount")
            outputs = tokens("candidatesTokenCount") + tokens("thoughtsTokenCount")
            result["usage"] = {"input_tokens": inputs, "output_tokens": outputs,
                               "total_tokens": tokens("totalTokenCount") or inputs + outputs}
        feedback = data.get("promptFeedback")
        if isinstance(feedback, dict) and feedback.get("blockReason"):
            result.update(status="incomplete", incomplete_details={"reason": "content_filter"})
            return result
        candidates = data.get("candidates")
        if not isinstance(candidates, list) or len(candidates) != 1 or not isinstance(candidates[0], dict):
            return result
        candidate = candidates[0]
        content = candidate.get("content", {})
        parts = content.get("parts", []) if isinstance(content, dict) else None
        if not isinstance(parts, list) or any(not isinstance(part, dict) for part in parts):
            return result
        texts = [part["text"] for part in parts if part.get("thought") is not True and isinstance(part.get("text"), str)]
        result["output"] = [{"type": "message", "content": [{"type": "output_text", "text": "".join(texts)}]}]
        reason = candidate.get("finishReason")
        if reason == "STOP":
            result["status"] = "completed"
        elif reason:
            blocked = ("SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY")
            result.update(status="incomplete", incomplete_details={"reason":
                "max_output_tokens" if reason == "MAX_TOKENS" else "content_filter" if reason in blocked else "unknown"})
        return result
