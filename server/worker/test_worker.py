import base64
import copy
from email import policy
from email.parser import BytesParser
import importlib.util
import io
import json
import math
import os
from pathlib import Path
import socket
import struct
import tempfile
import unittest
from unittest.mock import patch
import wave
import zipfile

import worker
import websocket


def draft():
    return {"name": "测试角色", "work": "原创", "profile": "安静", "sources": "", "base": "frame", "imagePrompt": "完整全身", "background": "green", "resolution": "768P", "fps": 15, "size": 240, "similarity": 0.18, "voiceSample": "sample", "voiceId": "voice-1", "actions": {state: {"description": "待机", "prompt": "呼吸循环", "first": "frame", "last": "", "linked": True, "text": "你好", "spokenText": "", "speed": 1} for state in worker.STATES}}


def text_response():
    return {"profile": "用户描述的角色", "matchedCharacter": True, "uncertainties": "所属作品待确认", "imagePrompt": "完整角色", "actions": {state: {"description": "轻微姿态变化", "prompt": "固定机位平滑循环", "text": "你好"} for state in worker.STATES}}


class MemoryTask(worker.Task):
    def __init__(self, kind, remote_id=""):
        service = worker.Worker()
        claim = {"uid": "user", "character": "pet", "lease": "lease", "assets": {}, "job": {"id": "job", "snapshot": draft(), "request": {"kind": kind, "state": "alert", "target": "base", "instruction": "轻微动作"}, "models": {"text": "text-model", "image": "gpt-image-2.6-flare", "video": "MiniMax-H3", "speech": "cosyvoice-v3.5-plus"}, "remoteId": remote_id}}
        super().__init__(service, claim)
        if kind in ("prepare", "image"):
            self.settings = {"PACKY_API_KEY": "test-packy-key"}
        self.updates = []
        self.calls = []
        self.options = []
        self.responses = []

    def update(self, **fields):
        self.updates.append(copy.deepcopy(fields))
        self.job.update(fields)
        return {"cancel": False}

    def api(self, url, body, key, paid=False, method=None, **options):
        self.calls.append((url, copy.deepcopy(body), paid))
        self.options.append(options)
        response = self.responses.pop(0)
        if isinstance(response, Exception):
            raise response
        return response

    def asset(self, asset_id, directory):
        return directory / (asset_id + ".png")

    def upload(self, path):
        return "uploaded-" + path.name


class MediaDiagnosticTests(unittest.TestCase):
    def test_failure_logs_job_and_safe_category_not_input(self):
        import subprocess
        secret = "https://secret.example/private?token=abcdef"
        for category, failure in [
            ("tool_unavailable", FileNotFoundError(secret)),
            ("timeout", subprocess.TimeoutExpired([secret], 2)),
            ("missing_encoder", b"Unknown encoder"),
            ("missing_filter", b"No such filter"),
            ("invalid_input", b"Invalid data found"),
            ("process_failure", b"other failure"),
        ]:
            with self.subTest(category=category):
                task = MemoryTask("image")
                result = ({"return_value": subprocess.CompletedProcess([], 1, b"", secret.encode() * 1000 + failure)}
                          if isinstance(failure, bytes) else {"side_effect": failure})
                with patch.object(worker.subprocess, "run", **result), patch.object(
                        task, "image", side_effect=lambda _: worker.run_media([secret])), self.assertLogs(worker.LOG) as log:
                    task.run()
                output = " ".join(log.output)
                self.assertIn("job FFmpeg category=" + category, output)
                self.assertLess(len(output), 200)
                self.assertEqual(task.updates[-1]["status"], "failed")
                self.assertNotIn("secret", output + task.updates[-1]["error"])
                self.assertNotIn(category, task.updates[-1]["error"])


class RegionEditTests(unittest.TestCase):
    def test_only_selected_pixels_are_replaced(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary)
            original = path / "base.png"
            worker.run_media(["-f", "lavfi", "-i", "testsrc=size=91x67,format=rgba,colorchannelmixer=aa=0.5", "-frames:v", "1", original])
            edit = worker.RegionEdit(original, path, {"left": 0, "right": 4800, "top": 8500, "bottom": 10000}, "green")
            generated = path / "generated.png"
            worker.run_media(["-f", "lavfi", "-i", "color=blue:size=256x256", "-frames:v", "1", generated])
            output = path / "result.png"
            edit.finish(generated, output)
            def rgba(image):
                return worker.run_media(["-i", image, "-frames:v", "1", "-pix_fmt", "rgba", "-f", "rawvideo", "pipe:1"])
            before, after = rgba(original), rgba(output)
            self.assertEqual(len(before), len(after))
            for y in range(67):
                for x in range(91):
                    index = (y * 91 + x) * 4
                    old, new = before[index:index+4], after[index:index+4]
                    if x < 44 and y >= 56:
                        self.assertGreater(new[2], 245)
                        self.assertNotEqual(old, new)
                    else:
                        self.assertEqual(old, new)


class TextResearchTests(unittest.TestCase):
    def setUp(self):
        mock = patch.object(worker, 'search_snippets', return_value=[{'url': 'https://example.org/character', 'title': '测试角色', 'excerpt': '角色介绍'}])
        self.search = mock.start()
        self.addCleanup(mock.stop)

    def answer(self, value):
        return {'choices': [{'message': {'content': json.dumps(dict({'usedSourceIds': ['S1']}, **value))}}]}

    def test_rejects_offline_uncited_or_unmatched_suggestions(self):
        for case in ('wrong-character', 'no-key', 'unknown-source', 'no-search'):
            with self.subTest(case=case):
                task = MemoryTask('rewrite')
                task.settings = {'ARK_API_KEY': '' if case == 'no-key' else 'test'}
                value = dict(text_response(), matchedCharacter=case != 'wrong-character')
                if case == 'unknown-source':
                    value['usedSourceIds'] = ['S999']
                if case == 'no-search':
                    self.search.return_value = []
                task.responses = [self.answer(value)]
                with self.assertRaises(worker.GenerationError):
                    task.text(Path('.'))
                self.assertEqual(len(task.calls), 0 if case in ('no-key', 'no-search') else 1)

    def test_prompt_reuses_verified_citations_despite_search_drift(self):
        for hits in ([], [{'url': 'https://example.org/other', 'title': '同名', 'excerpt': '其他作品'}]):
            task = MemoryTask('rewrite')
            task.settings = {'ARK_API_KEY': 'test'}
            task.request['target'] = 'prompt'
            task.observe_base_pose = lambda directory: '全身站立，双手垂在身体两侧'
            task.claim['adoptedEvidence'] = [{'id': 'P2', 'url': 'https://example.org/work', 'title': '角色', 'excerpt': '已查证'}]
            self.search.return_value = hits
            value = {'actions': {'alert': {'firstPrompt': '全身站立，双手垂在身体两侧', 'prompt': '从站立姿势抬眼提醒再回位'}}, 'usedSourceIds': ['P2']}
            task.responses = [self.answer(value)]
            task.text(Path('.'))
            self.assertEqual(json.loads(task.job['text']), {'actions': value['actions'], 'sources': 'https://example.org/work'})
            trace = task.job['researchTrace']
            self.assertEqual(len(trace['outcomes']), len(trace['queries']))
            payload = json.loads(trace['userInput'])
            self.assertEqual(payload['adoptedEvidence'], task.claim['adoptedEvidence'])
            self.assertIn('站立', payload['basePoseObservation'])
            self.assertNotIn('action', payload)
            self.assertEqual(payload['actionIntent'], task.draft['actions']['alert']['description'])
            self.assertEqual(json.loads(trace['reply']), value)
            task.responses = [self.answer(dict(value, usedSourceIds=['P99']))]
            with self.assertRaisesRegex(worker.GenerationError, '来源'):
                task.text(Path('.'))

    def test_prompt_uses_current_state_intent_even_when_base_pose_differs(self):
        for adopted in (False, True):
            for intent in ('微笑，抛起彩球再接住', '   '):
                with self.subTest(adopted=adopted, intent=intent):
                    task = MemoryTask('rewrite')
                    task.settings = {'ARK_API_KEY': 'test'}
                    task.request['target'] = 'prompt'
                    task.draft['actions']['alert']['description'] = intent
                    task.draft['profile'] = '平时很少笑'
                    task.observe_base_pose = lambda _: '面无表情，双手自然下垂，空手'
                    if adopted:
                        task.claim['adoptedEvidence'] = [{'id': 'P1', 'url': 'https://example.org/work'}]
                    pair = {'firstPrompt': '全身站姿', 'prompt': '五秒循环'}
                    task.responses = [self.answer({'matchedCharacter': True, 'usedSourceIds': ['P1' if adopted else 'S1'], 'actions': {'alert': pair}})]
                    task.text(Path('.'))
                    system, user = task.calls[-1][1]['messages']
                    payload = json.loads(user['content'][0]['text'])
                    self.assertEqual(payload['actionIntent'], intent.strip())
                    self.assertIn('空手', payload['basePoseObservation'])
                    self.assertIn('逐项落实' if intent.strip() else '用户未指定动作', system['content'])
                    self.assertNotIn('重新选动作', system['content'])

    def test_unverified_prompt_shows_reason_without_actions(self):
        task = MemoryTask('rewrite')
        task.settings = {'ARK_API_KEY': 'test'}
        task.request['target'] = 'prompt'
        task.observe_base_pose = lambda directory: '全身站立，双手垂在身体两侧'
        task.responses = [self.answer({'matchedCharacter': False, 'uncertainties': ['摘要来自其他作品']})]
        with self.assertRaisesRegex(worker.GenerationError, '其他作品'):
            task.text(Path('.'))
        self.assertIn('reply', task.job['researchTrace'])

    def test_research_is_text_only_and_uses_actual_citations(self):
        task = MemoryTask("research")
        task.settings = {"ARK_API_KEY": "test", "ARK_VISION": "true"}
        answer = {"matchedCharacter": True, "profile": "新档案", "sources": "https://invented.example"}
        task.responses = [self.answer(answer)]
        task.text(Path("."))
        result = json.loads(task.updates[-1]["text"])
        self.assertEqual(result, {"profile": "新档案", "sources": "https://example.org/character", "uncertainties": ""})
        content = task.calls[0][1]["messages"][1]["content"]
        self.assertEqual([part["type"] for part in content], ["text"])
        self.assertNotIn("profile", json.loads(content[0]["text"]))
        self.assertEqual(json.loads(content[0]['text'])['searchEvidence'][0]['id'], 'S1')

    def test_research_trace_survives_rejection_and_parse_errors(self):
        for raw in ('not JSON', json.dumps({'matchedCharacter': False, 'uncertainties': '摘要来自同名游戏'})):
            with self.subTest(raw=raw):
                task = MemoryTask('research')
                task.settings = {'ARK_API_KEY': 'private-test-key'}
                task.responses = [{'choices': [{'message': {'content': raw, 'reasoning_content': 'private-reasoning'}}]}]
                with self.assertRaises(worker.GenerationError) as error:
                    task.text(Path('.'))
                trace = task.job['researchTrace']
                self.assertEqual(trace['reply'], raw)
                self.assertEqual(trace['queries'], [call.args[0] for call in self.search.call_args_list[-len(trace['queries']):]])
                system, user = task.calls[0][1]['messages']
                self.assertEqual((trace['system'], trace['userInput']), (system['content'], user['content'][0]['text']))
                self.assertNotIn('private-', json.dumps(trace))
                self.assertNotIn('text', task.job)
                self.assertIn('JSON' if raw == 'not JSON' else '同名游戏', str(error.exception))

    def test_research_uncertainties_variants(self):
        for value, expected, error in (
            (["第一项 [S1]", "第二项"], "第一项 [来源1]\n第二项", None),
            ([], "", None), ("待确认", "待确认", None),
            (["有效", {}], None, "待核实事项"), (["字" * 4001], None, "12000"),
        ):
            with self.subTest(expected=expected, error=error):
                task = MemoryTask('research')
                task.settings = {'ARK_API_KEY': 'test'}
                task.responses = [self.answer({'matchedCharacter': True, 'profile': '资料', 'uncertainties': value})]
                if error:
                    with self.assertRaisesRegex(worker.GenerationError, error):
                        task.text(Path('.'))
                else:
                    task.text(Path('.'))
                    self.assertEqual(json.loads(task.job['text'])['uncertainties'], expected)

    def test_research_trace_without_model_submission(self):
        task = MemoryTask('research')
        task.settings = {'ARK_API_KEY': 'test'}
        self.search.side_effect = [OSError(), [], [], []]
        with self.assertRaises(worker.GenerationError):
            task.text(Path('.'))
        trace = task.job['researchTrace']
        self.assertEqual(len(trace['queries']), 4)
        self.assertIn('失败', trace['outcomes'][0])
        self.assertEqual(trace['outcomes'][1], '0 条可用摘要')
        self.assertNotIn('userInput', trace)
        self.assertFalse(task.calls)
        clipped = worker.trace_text(('🔎\n"' * 30000), 40000)
        self.assertIn('截断', clipped)
        self.assertLessEqual(len(json.dumps(clipped, ensure_ascii=False).encode()), 40000)

    def test_subtitle_typo_does_not_dominate_both_searches(self):
        queries = worker.research_queries({'name': '满穗', 'work': '饿殍 明末万里行'}, {})
        self.assertEqual(queries, ['饿殍 明末万里行 满穗', '饿殍 满穗'])
        dossier = worker.research_queries({'name': '满穗', 'work': '饿殍 明末万里行'}, {'kind': 'research'})
        self.assertEqual(dossier, queries + ['饿殍 满穗 性格 剧情 反应', '饿殍 满穗 原作 对白 说话方式'])

    def test_invalid_match_field_is_reported_as_format_error(self):
        task = MemoryTask('research')
        task.settings = {'ARK_API_KEY': 'test'}
        task.responses = [self.answer({'matchedCharacter': 'false'})]
        with self.assertRaisesRegex(worker.GenerationError, '格式有误'):
            task.text(Path('.'))

    def test_database_settings_override_environment_without_fallback(self):
        task = MemoryTask("design")
        task.settings = {"ARK_API_KEY": "", "ARK_VISION": "false"}
        with patch.dict(os.environ, {"ARK_API_KEY": "old-secret"}):
            self.assertEqual(task.setting("ARK_API_KEY"), "")
            self.assertEqual(task.setting("MINIMAX_API_KEY"), "")
        task.settings["ARK_API_KEY"] = "test"
        task.responses = [self.answer(text_response())]
        with tempfile.TemporaryDirectory() as temporary, patch.object(worker, "image_uri", side_effect=AssertionError("vision disabled")):
            task.text(Path(temporary))
        self.assertEqual(len(task.calls[0][1]["messages"][1]["content"]), 1)

    def test_design_uses_user_description_without_recycling_old_actions(self):
        task = MemoryTask("design")
        task.settings = {"ARK_VISION": "false", "ARK_API_KEY": "test"}
        task.draft.update(characterBrief="一位沉稳的机器人，没有耳朵", constraints="不使用桌椅", subject="右侧机器人")
        task.draft["actions"]["working"]["description"] = "错误旧动作：猫耳娘打字"
        task.draft["imagePrompt"] = "错误旧图片提示词"
        value = text_response()
        value["sources"] = "https://invented.example/profile"
        task.responses = [self.answer(value)]
        with tempfile.TemporaryDirectory() as temporary:
            task.text(Path(temporary))
        payload = json.loads(task.calls[0][1]["messages"][1]["content"][0]["text"])
        self.assertEqual(payload["character"]["characterBrief"], "一位沉稳的机器人，没有耳朵")
        self.assertEqual(payload["character"]["constraints"], "不使用桌椅")
        self.assertFalse(payload["imageUnderstandingAvailable"])
        self.assertNotIn("错误旧", json.dumps(payload, ensure_ascii=False))
        result = json.loads(task.job["text"])
        self.assertEqual(result["sources"], "https://example.org/character")
        self.assertIn("待确认", result["uncertainties"])

    def test_rewrite_limits_input_and_output_to_selected_action(self):
        task = MemoryTask("rewrite")
        task.settings = {"ARK_VISION": "false", "ARK_API_KEY": "test"}
        task.draft["actions"]["working"]["description"] = "其他动作的独有内容"
        task.responses = [self.answer(text_response())]
        with tempfile.TemporaryDirectory() as temporary:
            task.text(Path(temporary))
        payload = json.loads(task.calls[0][1]["messages"][1]["content"][0]["text"])
        self.assertEqual(payload["action"], task.draft["actions"]["alert"])
        self.assertNotIn("其他动作的独有内容", json.dumps(payload, ensure_ascii=False))
        self.assertNotIn("web_search_options", task.calls[0][1])
        self.assertEqual(task.draft["name"], payload["character"]["name"])
        self.assertEqual(json.loads(task.job["text"]), {"sources": "https://example.org/character", "actions": {"alert": text_response()["actions"]["alert"]}})

    def test_prompt_only_rewrite_does_not_require_or_publish_other_fields(self):
        task = MemoryTask("rewrite")
        task.settings = {"ARK_API_KEY": "test"}
        task.request["target"] = "prompt"
        task.observe_base_pose = lambda directory: "保持站姿"
        result = text_response()
        pair = {"firstPrompt": "低头站立，双脚并拢", "prompt": "从低头站姿抬头再回位"}
        result["actions"]["alert"] = dict(pair, lastPrompt="不采用")
        task.responses = [self.answer(result)]
        with tempfile.TemporaryDirectory() as temporary:
            task.text(Path(temporary))
        self.assertEqual(json.loads(task.job["text"])["actions"], {"alert": pair})
        self.assertEqual(len(task.calls), 1)
        for missing in pair:
            with self.subTest(missing=missing):
                result["actions"]["alert"] = {k: v for k, v in pair.items() if k != missing}
                task.responses = [self.answer(result)]
                with self.assertRaises(worker.GenerationError):
                    task.text(Path("."))

    def test_missing_or_malformed_action_is_rejected(self):
        for invalid in ({"actions": {}}, {"actions": {"alert": {"description": [], "prompt": "x", "text": "x"}}}):
            with self.subTest(invalid=invalid):
                task = MemoryTask("rewrite")
                task.settings = {"ARK_API_KEY": "test"}
                invalid["matchedCharacter"] = True
                task.responses = [self.answer(invalid)]
                with tempfile.TemporaryDirectory() as temporary, self.assertRaises(worker.GenerationError):
                    task.text(Path(temporary))
                self.assertNotEqual(task.job.get("status"), "succeeded")

class ProviderContractTests(unittest.TestCase):
    def test_prepare_uses_original_image_and_preserves_identity_constraints(self):
        task = MemoryTask("prepare")
        task.draft.update(reference="original", subject="右侧红衣角色", characterBrief="没有动物耳朵", constraints="禁止桌椅")
        original = copy.deepcopy(task.draft)
        task.responses = [{"data": [{"b64_json": base64.b64encode(b"result-png").decode()}]}]
        with tempfile.TemporaryDirectory() as temporary, patch.object(worker, "image_uri", return_value="data:image/png;base64,UE5H") as encode, patch.object(worker, "run_media"):
            task.image(Path(temporary))
            self.assertEqual((Path(temporary) / "result-image").read_bytes(), b"result-png")
        self.assertEqual(encode.call_args.args[0].name, "original.png")
        self.assertEqual(task.calls[0][0], "https://slb-v1.api.fan/v1/images/edits")
        message = BytesParser(policy=policy.default).parsebytes(("Content-Type: " + task.options[0]["content_type"] + "\r\n\r\n").encode() + task.calls[0][1])
        fields = {part.get_param("name", header="content-disposition"): part.get_payload(decode=True) for part in message.iter_parts()}
        prompt = fields["prompt"].decode()
        self.assertEqual(fields["image"], b"PNG")
        self.assertEqual(fields["model"], b"gpt-image-2.6-flare")
        self.assertEqual(fields["n"], b"1")
        self.assertEqual(fields["size"], b"auto")
        self.assertEqual(fields["quality"], b"medium")
        self.assertEqual(fields["output_format"], b"png")
        for expected in ("右侧红衣角色", "没有动物耳朵", "禁止桌椅", "移除原背景", "不添加猫耳", "合理补全"):
            self.assertIn(expected, prompt)
        self.assertEqual(task.draft, original)
        self.assertEqual(task.job["output"], "uploaded-frame.png")

    def test_minimax_lite_references_do_not_mix_frame_roles(self):
        task = MemoryTask("video")
        task.draft.update(characterBrief="无耳朵的机器人", constraints="不使用桌椅")
        task.job["models"]["video"] = "MiniMax-H3-Lite"
        task.draft["actions"]["alert"]["videoMode"] = "references"
        task.draft["actions"]["alert"]["references"] = [{"asset": "front", "description": "服装"}, {"asset": "side", "description": "侧面"}]
        task.responses = [{"task_id": "ref-1"}, {"task": {"status": "succeeded", "content": {"url": "https://cdn.hailuoai.com/result.mp4"}}}]
        with tempfile.TemporaryDirectory() as temporary, patch.object(worker, "image_uri", return_value="data:image/png;base64,AAA"), patch.object(worker, "download_media", side_effect=lambda url, target: target):
            task.finish_animation = lambda source, target: None
            task.video(Path(temporary))
        body = task.calls[0][1]
        self.assertEqual(body["model"], "MiniMax-H3-Lite")
        self.assertEqual(body["ratio"], "1:1")
        self.assertEqual([item["role"] for item in body["content"][1:]], ["reference_image", "reference_image"])
        self.assertIn("参考图2：侧面", body["content"][0]["text"])
        self.assertIn("无耳朵的机器人", body["content"][0]["text"])
        self.assertIn("不使用桌椅", body["content"][0]["text"])

    def test_minimax_v2_frames_and_remote_recovery(self):
        with tempfile.TemporaryDirectory() as temporary, patch.object(worker, "image_uri", return_value="data:image/png;base64,AAA"), patch.object(worker, "download_media", side_effect=lambda url, target: target):
            directory = Path(temporary)
            task = MemoryTask("video")
            task.responses = [{"task_id": "remote-1"}, {"task": {"status": "succeeded", "content": {"url": "https://cdn.hailuoai.com/result.mp4"}}}]
            task.finish_animation = lambda source, target: None
            task.video(directory)
            body = task.calls[0][1]
            self.assertEqual(body["model"], "MiniMax-H3")
            self.assertEqual([item.get("role") for item in body["content"][1:]], ["first_frame", "last_frame"])
            self.assertEqual(body["content"][1]["image_url"], body["content"][2]["image_url"])
            self.assertEqual(task.job["remoteId"], "remote-1")
            resumed = MemoryTask("video", "remote-1")
            resumed.responses = [{"task": {"status": "succeeded", "content": {"url": "https://cdn.hailuoai.com/result.mp4"}}}]
            resumed.finish_animation = lambda source, target: None
            resumed.video(directory)
            self.assertEqual(len(resumed.calls), 1)
            self.assertIsNone(resumed.calls[0][1])
            self.assertFalse(resumed.calls[0][2])

    def test_cosyvoice_clone_contract_and_no_reclone_on_resume(self):
        with tempfile.TemporaryDirectory() as temporary, patch.object(worker, "normalize_voice", return_value="data:audio/wav;base64,AAAA"):
            task = MemoryTask("clone")
            task.responses = [{"output": {"voice_id": "cosyvoice-1"}}, {"output": {"status": "OK"}}]
            task.clone(Path(temporary))
            request = task.calls[0][1]
            self.assertEqual(request["input"]["audio"], "data:audio/wav;base64,AAAA")
            self.assertNotIn("url", request["input"])
            self.assertEqual(request["input"]["target_model"], "cosyvoice-v3.5-plus")
            self.assertEqual(task.job["voiceId"], "cosyvoice-1")
            resumed = MemoryTask("clone", "cosyvoice-1")
            resumed.responses = [{"output": {"status": "OK"}}]
            resumed.clone(Path(temporary))
            self.assertEqual(resumed.calls[0][1]["input"]["action"], "query_voice")
            self.assertFalse(resumed.calls[0][2])

    def test_speech_uses_corrected_text_and_existing_voice(self):
        task = MemoryTask("speech")
        task.draft["actions"]["alert"]["spokenText"] = "请看这里"
        with tempfile.TemporaryDirectory() as temporary, patch.object(task, "synthesize") as synthesize, patch.object(worker, "run_media"):
            task.speech(Path(temporary))
        self.assertEqual(synthesize.call_args.args[:2], ("请看这里", "voice-1"))
        self.assertEqual(task.job["status"], "succeeded")

    def test_cosyvoice_websocket_audio_and_event_sequence(self):
        class Connection:
            def __init__(self):
                self.commands = []
                self.messages = ["task-started", b"\x00\x01" * 240, "task-finished"]
                self.closed = False

            def send(self, message):
                self.commands.append(json.loads(message))

            def settimeout(self, value):
                pass

            def recv(self):
                event = self.messages.pop(0)
                if isinstance(event, bytes):
                    return event
                return json.dumps({"header": {"event": event, "task_id": self.commands[0]["header"]["task_id"]}})

            def close(self):
                self.closed = True

        connection = Connection()
        task = MemoryTask("speech")
        task.settings = {"DASHSCOPE_API_KEY": "test-key", "DASHSCOPE_WORKSPACE_ID": "workspace", "DASHSCOPE_REGION": "cn-beijing"}
        with tempfile.TemporaryDirectory() as temporary, patch.object(websocket, "create_connection", return_value=connection) as connect:
            target = Path(temporary) / "speech.wav"
            task.synthesize("请确认。", "voice-1", target)
            with wave.open(str(target)) as audio:
                self.assertEqual(audio.getnframes(), 240)
                self.assertEqual(audio.getframerate(), 24000)
        self.assertEqual(connect.call_args.args[0], "wss://workspace.cn-beijing.maas.aliyuncs.com/api-ws/v1/inference")
        self.assertEqual([item["header"]["action"] for item in connection.commands], ["run-task", "continue-task", "finish-task"])
        self.assertEqual(len({item["header"]["task_id"] for item in connection.commands}), 1)
        self.assertEqual(connection.commands[0]["payload"]["model"], "cosyvoice-v3.5-plus")
        self.assertEqual(connection.commands[1]["payload"]["input"]["text"], "请确认。")
        self.assertTrue(connection.closed)
        self.assertTrue(task.paid)

    def test_packy_generation_matches_skill_parameters_without_reference(self):
        task = MemoryTask("image")
        task.draft.update(base="", characterBrief="没有尾巴的机器人", constraints="保持金属身体")
        task.settings["PACKY_BASE_URL"] = "https://slb-v1.api.fan/v1/"
        task.job["imagePrompt"] = "没有尾巴的机器人，保持金属身体"
        task.responses = [{"data": [{"b64_json": base64.b64encode(b"result-png").decode()}]}]
        with tempfile.TemporaryDirectory() as temporary, patch.object(worker, "image_uri", side_effect=AssertionError("no reference")), patch.object(worker, "download_media", side_effect=AssertionError("no CDN download")), patch.object(worker, "run_media"):
            task.image(Path(temporary))
        url, body, paid = task.calls[0]
        self.assertEqual(url, "https://slb-v1.api.fan/v1/images/generations")
        self.assertTrue(paid)
        self.assertEqual({name: value for name, value in body.items() if name != "prompt"}, {"model": "gpt-image-2.6-flare", "n": 1, "size": "auto", "quality": "medium", "output_format": "png"})
        self.assertEqual(task.options[0]["timeout"], 600)
        self.assertEqual(task.options[0]["response_limit"], worker.MAX_IMAGE_RESPONSE)
        prompt = body["prompt"]
        self.assertEqual(prompt, task.job["imagePrompt"])
        self.assertIn("保持金属身体", prompt)

    def test_bailian_redraw_uses_base_image_and_requested_side_prompt(self):
        for side in ('first', 'last'):
            with self.subTest(side=side):
                task = MemoryTask('image')
                task.settings = {'DASHSCOPE_API_KEY': 'test'}
                task.job['models']['image'] = 'qwen-image-3.0-pro'
                task.request['target'] = 'alert:' + side
                task.draft['actions']['alert'][side] = 'previous-' + side
                task.job['imagePrompt'] = '测试帧描述 ' + side
                task.responses = [worker.GenerationError('stop after capturing request')]
                with patch.object(worker, 'image_uri', return_value='data:image/png;base64,UE5H') as encode:
                    with self.assertRaisesRegex(worker.GenerationError, 'capturing request'):
                        task.image(Path('.'))
                self.assertEqual(encode.call_args.args[0], Path(task.draft['base'] + '.png'))
                self.assertEqual(task.calls[0][1]['input']['messages'][0]['content'], [
                    {'image': encode.return_value}, {'text': task.job['imagePrompt']}])

    def test_frame_redraw_uses_base_and_snapshot_model(self):
        task = MemoryTask("image")
        task.job["models"]["image"] = "gpt-image-2.6-sunburst"
        task.settings["PACKY_IMAGE_MODEL"] = "gpt-image-2.6-flare"
        task.request["target"] = "alert:first"
        task.draft["actions"]["alert"]["first"] = "selected-frame"
        task.responses = [{"data": [{"b64_json": "UE5H"}]}]
        with tempfile.TemporaryDirectory() as temporary, patch.object(worker, "image_uri", return_value="data:image/png;base64,UE5H") as encode, patch.object(worker, "run_media"):
            task.image(Path(temporary))
        self.assertEqual(encode.call_args.args[0].name, task.draft["base"] + ".png")
        self.assertTrue(task.calls[0][0].endswith("/images/edits"))
        self.assertIn(b"gpt-image-2.6-sunburst", task.calls[0][1])

    def test_packy_does_not_fall_back_to_aliyun_or_resubmit_legacy_models(self):
        for settings, model in (({"PACKY_API_KEY": "", "DASHSCOPE_API_KEY": "ali-key"}, "gpt-image-2.6-flare"), ({"PACKY_API_KEY": "key"}, "qwen-image-3.0")):
            with self.subTest(model=model):
                task = MemoryTask("image")
                task.settings = settings
                task.job["models"]["image"] = model
                with tempfile.TemporaryDirectory() as temporary, self.assertRaises(worker.GenerationError):
                    task.image(Path(temporary))
                self.assertFalse(task.calls)
                self.assertFalse(task.paid)

    def test_packy_rejects_missing_malformed_or_oversized_images(self):
        for result in ({}, {"data": []}, {"data": [{"url": "https://untrusted.example/image.png"}]}, {"data": [{"b64_json": "!invalid"}]}, {"data": [{"b64_json": None}]}, {"data": [{"b64_json": ""}]}, {"data": [{"b64_json": "UE5H"}]}):
            with self.subTest(result=result):
                task = MemoryTask("image")
                task.draft["base"] = ""
                task.responses = [result]
                with tempfile.TemporaryDirectory() as temporary, patch.object(worker, "MAX_MEDIA", 2), patch.object(worker, "run_media") as media, self.assertRaises(worker.GenerationError):
                    task.image(Path(temporary))
                media.assert_not_called()
                self.assertNotEqual(task.job.get("status"), "succeeded")

    def test_packy_timeout_is_uncertain_and_never_retried(self):
        task = MemoryTask("image")
        task.api = worker.Task.api.__get__(task)
        task.draft["base"] = ""
        with tempfile.TemporaryDirectory() as temporary, patch.object(worker, "request_json", side_effect=TimeoutError) as request, self.assertRaises(worker.Uncertain):
            task.image(Path(temporary))
        request.assert_called_once()
        self.assertEqual(request.call_args.kwargs["timeout"], 600)
        self.assertEqual(request.call_args.args[2]["Authorization"], "Bearer test-packy-key")
        self.assertEqual(task.job["phase"], "submitting")
        self.assertTrue(task.paid)

    def test_explicit_failed_remote_task_is_not_retried(self):
        task = MemoryTask("video", "failed-remote")
        task.responses = [{"task": {"status": "failed"}}]
        with tempfile.TemporaryDirectory() as temporary, self.assertRaisesRegex(worker.GenerationError, "视频生成未成功"):
            task.video(Path(temporary))
        self.assertEqual(len(task.calls), 1)

    def test_uncertain_paid_submission_is_not_retried(self):
        service = worker.Worker()
        task = worker.Task(service, MemoryTask("speech").claim)
        task.update = lambda **fields: task.job.update(fields)
        with patch.object(worker, "request_json", side_effect=TimeoutError), self.assertRaises(worker.Uncertain):
            task.api("https://example.com/api", {"request": "paid"}, "key", paid=True)
        self.assertEqual(task.job["phase"], "submitting")


class MediaSafetyTests(unittest.TestCase):
    def test_image_response_limit_accepts_base64_above_generic_json_limit(self):
        response = json.dumps({"data": [{"b64_json": base64.b64encode(b"a" * (2 * 1024 * 1024)).decode()}]}).encode()
        with patch.object(worker.urllib.request, "urlopen", return_value=io.BytesIO(response)):
            result = worker.request_json("https://slb-v1.api.fan/images/generations", {}, response_limit=worker.MAX_IMAGE_RESPONSE)
        self.assertEqual(len(base64.b64decode(result["data"][0]["b64_json"])), 2 * 1024 * 1024)
        with patch.object(worker.urllib.request, "urlopen", return_value=io.BytesIO(response)), self.assertRaises(worker.GenerationError):
            worker.request_json("https://slb-v1.api.fan/images/generations", {})

    def test_multipart_is_sent_unchanged_with_authorization(self):
        body, content_type = worker.image_edit_body({"prompt": "中文角色", "n": 1}, b"PNG")
        with patch.object(worker.urllib.request, "urlopen", return_value=io.BytesIO(b'{"data": []}')) as request:
            worker.request_json("https://slb-v1.api.fan/images/edits", body, {"Content-Type": content_type, "Authorization": "Bearer private-key"}, timeout=600)
        sent = request.call_args.args[0]
        self.assertEqual(sent.data, body)
        self.assertEqual(sent.get_header("Content-type"), content_type)
        self.assertEqual(sent.get_header("Authorization"), "Bearer private-key")
        self.assertEqual(request.call_args.kwargs["timeout"], 600)

    def test_packy_error_does_not_expose_provider_message(self):
        response = b'{"error": {"code": "InvalidKey", "message": "private-key"}}'
        with patch.object(worker.urllib.request, "urlopen", return_value=io.BytesIO(response)), self.assertRaisesRegex(worker.GenerationError, "InvalidKey") as failure:
            worker.request_json("https://slb-v1.api.fan/images/generations", {})
        self.assertNotIn("private-key", str(failure.exception))

    def test_private_http_and_unknown_downloads_rejected(self):
        for url in ("http://cdn.hailuoai.com/a.mp4", "https://127.0.0.1/a", "https://unknown.example/a", "https://user:pass@cdn.hailuoai.com/a"):
            with self.assertRaises(worker.GenerationError):
                worker.validate_media_url(url)
        with patch.object(socket, "getaddrinfo", return_value=[(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("127.0.0.1", 443))]), self.assertRaises(worker.GenerationError):
            worker.validate_media_url("https://cdn.hailuoai.com/private.mp4")

    def test_real_ffmpeg_transparency_frames_and_voice_validation(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            source = directory / "source.mp4"
            worker.run_media(["-f", "lavfi", "-i", "color=c=0x00ff00:s=240x240:r=15:d=1", "-vf", "drawbox=x=80:y=70:w=80:h=110:color=red:t=fill", "-c:v", "mpeg4", source])
            output, master, quality = worker.export_animation(source, directory, draft())
            self.assertTrue(output.read_bytes().startswith(b"GIF89a"))
            with zipfile.ZipFile(master) as archive:
                self.assertEqual(len([name for name in archive.namelist() if name.endswith(".png")]), 15)
                self.assertEqual(json.loads(archive.read("parameters.json"))["fps"], 15)
            pixels = (directory / "first.rgba").read_bytes()
            self.assertIn(0, pixels[3::4])
            self.assertIn(255, pixels[3::4])
            self.assertEqual(len(quality["notes"]), 2)
            sample = directory / "short.wav"
            with wave.open(str(sample), "wb") as audio:
                audio.setnchannels(1)
                audio.setsampwidth(2)
                audio.setframerate(24000)
                audio.writeframes(b"".join(struct.pack("<h", int(12000 * math.sin(index / 12))) for index in range(24000)))
            with self.assertRaisesRegex(worker.GenerationError, "10–60"):
                worker.normalize_voice(sample, directory / "normalized.wav")

    def test_actual_background_sampling_preserves_subject(self):
        for background, color in (("green", "0x18c030"), ("blue", "0x193bbf")):
            with self.subTest(background=background), tempfile.TemporaryDirectory() as temporary:
                directory = Path(temporary)
                source = directory / "source.mp4"
                worker.run_media(["-f", "lavfi", "-i", "color=c=%s:s=240x240:r=15:d=1" % color, "-vf", "drawbox=x=80:y=70:w=80:h=110:color=red:t=fill", "-c:v", "mpeg4", source])
                settings = draft()
                settings["background"] = background
                _, master, _ = worker.export_animation(source, directory, settings)
                pixels = (directory / "first.rgba").read_bytes()
                self.assertEqual(pixels[3], 0)
                self.assertEqual(pixels[(32 * 64 + 32) * 4 + 3], 255)
                with zipfile.ZipFile(master) as archive:
                    actual = json.loads(archive.read("parameters.json"))["keyColor"]
                    self.assertTrue(all(abs(int(actual[index:index + 2], 16) - int(color[index:index + 2], 16)) < 8 for index in (2, 4, 6)))

    def test_crop_fringe_preserves_enclosed_subject_colors(self):
        for background, tint in (("green", (12, 96, 27)), ("blue", (12, 27, 96))):
            image = worker.Image.new("RGBA", (32, 32))
            image.paste((*tint, 255), (6, 6, 26, 26))
            image.paste((94, 62, 58, 255), (8, 8, 24, 24))
            image.paste((*tint, 255), (12, 12, 20, 20))
            clean = worker.clean_key_fringe(image, background)
            self.assertEqual(clean.getpixel((7, 16))[3], 0)
            self.assertEqual(clean.getpixel((8, 16)), image.getpixel((8, 16)))
            self.assertEqual(clean.getpixel((16, 16)), image.getpixel((16, 16)))

    def test_background_sampling_falls_back_without_matching_border(self):
        with patch.object(worker, "run_media", return_value=bytes([200, 100, 80]) * 4096):
            self.assertEqual(worker.background_color("source.mp4", "green"), "0x00ff00")


if __name__ == "__main__":
    unittest.main()
