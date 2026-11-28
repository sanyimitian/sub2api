import copy
import json
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from unittest.mock import Mock, patch

from engine import Engine
from gemini import GeminiClient, endpoint, request_body, thinking_config
from store import Store
from transport import RequestFailure
from test_worker import Fixture, FakeGrader


def answer(reason="STOP"):
    return {"modelVersion": "gemini-4-argon", "candidates": [{"finishReason": reason,
        "content": {"parts": [{"thought": True, "text": "private reasoning"}, {"text": "42"}]}}],
        "usageMetadata": {"promptTokenCount": 706, "candidatesTokenCount": 1088,
                          "thoughtsTokenCount": 9063, "totalTokenCount": 10857}}


class GeminiTests(unittest.TestCase):
    def setUp(self):
        self.payload = {"model": "gemini-4-argon-high", "instructions": "Solve independently.",
                        "input": [{"role": "user", "content": "Return 42"}], "reasoning": {"effort": "medium"}}

    def test_endpoint_prefixes_and_invalid_models(self):
        for base in ("https://example.com", "https://example.com/v1", "https://example.com/v1beta"):
            self.assertEqual(endpoint(base, "models/gemini-4-argon"), "https://example.com/v1beta/models/gemini-4-argon:generateContent")
        self.assertEqual(endpoint("https://example.com/proxy/v1", "gemini-4-argon"), "https://example.com/proxy/v1beta/models/gemini-4-argon:generateContent")
        for model in ("../x", "", "..", "x?key=y", "x#y", "a/b", "a\\b"):
            with self.subTest(model=model), self.assertRaises(RequestFailure):
                endpoint("https://example.com", model)

    def test_thinking_mapping_and_no_injected_output_limit(self):
        cases = [("gemini-4-argon-high", "medium", {}), ("gemini-4-argon", "medium", {"thinkingLevel": "medium"}),
                 ("gemini-4-argon", "xhigh", {"thinkingLevel": "high"}),
                 ("gemini-4-hydrogen", "xhigh", {"thinkingLevel": "xhigh"}),
                 ("gemini-3-pro-preview", "medium", {"thinkingLevel": "high"}),
                 ("gemini-3.1-pro-preview", "medium", {"thinkingLevel": "medium"}),
                 ("gemini-2.5-pro", "xhigh", {"thinkingBudget": 32768}),
                 ("gemini-2.5-flash", "high", {"thinkingBudget": 24576}),
                 ("gemini-2.0-flash", "medium", {})]
        for model, effort, expected in cases:
            with self.subTest(model=model):
                self.assertEqual(thinking_config(model, effort), expected)
                payload = copy.deepcopy(self.payload)
                payload.update(model=model, reasoning={"effort": effort})
                body = request_body(payload)
                self.assertNotIn("maxOutputTokens", json.dumps(body))
                self.assertEqual(body["contents"][0]["parts"][0]["text"], "Return 42")

    def test_final_answer_thought_usage_and_incomplete_states(self):
        result = GeminiClient.response(answer(), "alias")
        self.assertEqual(result["status"], "completed")
        self.assertEqual(result["output"][0]["content"][0]["text"], "42")
        self.assertEqual(result["usage"], {"input_tokens": 706, "output_tokens": 10151, "total_tokens": 10857})
        for finish, reason in (("MAX_TOKENS", "max_output_tokens"), ("SAFETY", "content_filter"), ("OTHER", "unknown")):
            result = GeminiClient.response(answer(finish), "alias")
            self.assertEqual(result["status"], "incomplete")
            self.assertEqual(result["incomplete_details"]["reason"], reason)
        self.assertEqual(GeminiClient.response({"promptFeedback": {"blockReason": "SAFETY"}}, "alias")["status"], "incomplete")
        for data in ({}, {"candidates": [{}]}, {"candidates": "invalid"}, {"candidates": [None]},
                     {"candidates": [{"finishReason": "STOP", "content": {"parts": [None]}}]}):
            self.assertEqual(GeminiClient.response(data, "alias")["status"], "failed")

    def test_pinned_native_http_auth_redaction_and_no_redirects(self):
        seen = []
        response_status = [200, 302, 409]
        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *_): pass
            def do_POST(self):
                seen.append((self.path, dict(self.headers), json.loads(self.rfile.read(int(self.headers["Content-Length"])))))
                status = response_status.pop(0)
                data = answer()
                data["echo"] = "fixture-secret"
                if status == 409:
                    data = {"error": {"code": "BENCHMARK_GROUP_CHANGED"}}
                body = json.dumps(data).encode()
                self.send_response(status)
                self.send_header("Location", "http://127.0.0.1:1/leak")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        url = f"http://never-resolve.invalid:{server.server_port}/v1"
        with patch("transport.public_addresses", return_value=["127.0.0.1"]):
            result = GeminiClient().generate(url, "fixture-secret", self.payload, group_id=17)
            self.assertNotIn("fixture-secret", json.dumps(result))
            self.assertEqual(seen[0][0], "/v1beta/models/gemini-4-argon-high:generateContent")
            headers = {k.lower(): v for k, v in seen[0][1].items()}
            self.assertEqual(headers["x-goog-api-key"], "fixture-secret")
            self.assertEqual(headers["x-sub2api-benchmark-group-id"], "17")
            self.assertEqual(headers["host"], f"never-resolve.invalid:{server.server_port}")
            self.assertNotIn("maxOutputTokens", json.dumps(seen[0][2]))
            for status in (302, 409):
                with self.assertRaises(RequestFailure) as error:
                    GeminiClient().generate(url, "fixture-secret", self.payload, group_id=17)
                self.assertEqual(error.exception.status, status)
            self.assertEqual(len(seen), 3)
        with self.assertRaises(RequestFailure):
            GeminiClient().generate(f"http://127.0.0.1:{server.server_port}", "fixture-secret", self.payload)


class GeminiModeTests(Fixture):
    def test_schedule_execution_retest_export_and_artifacts(self):
        self.store.refresh({"coding": 0, "math": 1, "reasoning": 0})
        plan = self.store.create_schedule({"base_url": "https://example.com/v1", "api_key": "secret",
            "model": "gemini-4-argon-high", "effort": "medium", "name": "Native", "cron_expression": "@every 1h",
            "evaluation_mode": "gemini", "public_results": True, "group_id": 17, "group_name": "Gemini"})
        run = self.store.run_schedule(plan["id"])
        api, native, cli = Mock(), Mock(), Mock()
        native.generate.return_value = GeminiClient.response(answer(), "alias")
        engine = Engine(self.store, api, FakeGrader(), claude_client=cli, gemini_client=native)
        engine.execute_claimed(self.store.claim())
        api.generate.assert_not_called()
        cli.generate.assert_not_called()
        self.assertEqual(native.generate.call_args.kwargs, {"group_id": 17})
        saved = self.store.detail(run["id"])
        self.assertEqual(saved["status"], "completed")
        self.assertEqual(saved["results"][0]["answer"], "42")
        self.assertEqual(self.store.public_results()["items"][0]["evaluation_mode"], "gemini")
        artifact = json.loads((self.store.directory / "artifacts" / run["id"] / "001.json").read_text(encoding="utf-8"))
        self.assertIn("contents", artifact["request"])
        self.assertNotIn("maxOutputTokens", json.dumps(artifact["request"]))
        self.assertEqual(self.store.rerun(run["id"])["evaluation_mode"], "gemini")
        reopened = Store(self.root / "data", self.store.bank, clock=lambda: self.date)
        self.assertEqual(reopened.detail(run["id"])["evaluation_mode"], "gemini")
        self.store.update_schedule(plan["id"], {"evaluation_mode": "responses"})
        self.assertEqual(self.store.detail(run["id"])["evaluation_mode"], "gemini")
        self.assertEqual(self.store.run_schedule(plan["id"])["evaluation_mode"], "responses")

    def test_truncated_answer_is_not_graded(self):
        self.store.refresh({"coding": 0, "math": 1, "reasoning": 0})
        run = self.create(evaluation_mode="gemini")
        native, grader = Mock(), Mock()
        native.generate.return_value = GeminiClient.response(answer("MAX_TOKENS"), "alias")
        Engine(self.store, Mock(), grader, gemini_client=native).execute_claimed(self.store.claim())
        grader.grade.assert_not_called()
        self.assertEqual(self.store.detail(run["id"])["results"][0]["incomplete_reason"], "max_output_tokens")
