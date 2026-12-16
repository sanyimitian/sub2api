import io
import json
import unittest
from unittest.mock import Mock, patch

from engine import Engine
from test_worker import Fixture, FakeGrader
from transport import RequestFailure, read_responses_stream


def events(*objects):
    return io.BytesIO(b': ping\r\n\r\n' + b''.join(
        b'data: ' + json.dumps(obj).encode() + b'\r\n\r\n' for obj in objects))


ANSWER = {'status': 'completed', 'output': [{'type': 'message', 'content': [{'type': 'output_text', 'text': '42'}]}]}
DELTA = {'type': 'response.output_text.delta', 'delta': '4'}


class StreamTests(unittest.TestCase):
    def test_delta_metadata_and_final_output(self):
        start = {'type': 'response.created', 'response': {'model': 'actual'}}
        for final in ({}, ANSWER):
            data = read_responses_stream(events(start, DELTA, {**DELTA, 'delta': '2'},
                {'type': 'response.completed', 'response': {**final, 'usage': {'total_tokens': 22}}}))
            self.assertEqual(data, {**ANSWER, 'model': 'actual', 'usage': {'total_tokens': 22}})

    def test_done_events_do_not_duplicate_text(self):
        data = read_responses_stream(events(DELTA, {'type': 'response.output_text.done', 'text': '42'},
            {'type': 'response.output_item.done', 'item': ANSWER['output'][0]},
            {'type': 'response.completed', 'response': {'output': []}}))
        self.assertEqual(data, ANSWER)

    def test_no_partial_grades(self):
        for stream in (events(DELTA), events(DELTA, {'type': 'response.failed'}),
                       events(DELTA, {'type': 'response.incomplete', 'response': {}}),
                       io.BytesIO(b'data: [DONE]\n\n'), io.BytesIO(b'x' * (8 * 1024 * 1024 + 1))):
            with self.assertRaises(RequestFailure):
                read_responses_stream(stream)
        self.assertEqual(read_responses_stream(events(DELTA, {'type': 'response.incomplete',
            'response': {'status': 'incomplete', 'incomplete_details': {'reason': 'content_filter'}}}))['status'], 'incomplete')


class ModeTests(Fixture):
    @patch('engine.time.sleep')
    def test_fallback_and_forced_modes(self, sleep):
        self.store.refresh({'coding': 0, 'math': 2, 'reasoning': 0})
        for mode, expected in [('auto', [True, None, None]), ('stream', [True] * 3), ('non_stream', [None] * 3)]:
            client = Mock(generate=Mock(side_effect=[RequestFailure('rejected', 400), ANSWER, ANSWER]))
            run = self.create(request_mode=mode)
            Engine(self.store, client, FakeGrader()).execute(self.store.claim())
            self.assertEqual([call.args[2].get('stream') for call in client.generate.call_args_list], expected)
            self.assertEqual(self.store.detail(run['id'])['pass_rate'], 100)

    @patch('engine.time.sleep')
    def test_retry_stays_streaming(self, sleep):
        self.store.refresh({'coding': 0, 'math': 1, 'reasoning': 0})
        client = Mock(generate=Mock(side_effect=[RequestFailure('busy', 502), RequestFailure('broken'), ANSWER]))
        grader = Mock(wraps=FakeGrader())
        self.create()
        Engine(self.store, client, grader).execute(self.store.claim())
        self.assertTrue(all(call.args[2]['stream'] for call in client.generate.call_args_list))
        grader.grade.assert_called_once()
