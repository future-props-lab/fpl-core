import asyncio

import pytest

from dsh_core_worker.extracted.apps.model_service.generation import visual_submission


@pytest.mark.parametrize("provider_kind", ["autodl_video", "volcengine_video"])
def test_audio_reference_uses_audio_scope_when_building_inline_payload(monkeypatch, provider_kind):
    reads = []
    submitted = {}

    async def data_uri(identity, owner, expected_kind="image"):
        actual_kind = "audio" if identity == "voice" else "image"
        assert expected_kind == actual_kind
        reads.append((identity, expected_kind))
        return f"data:{actual_kind}/test;base64,AA=="

    async def unused(*args, **kwargs):
        raise AssertionError("Inline references must not use another delivery path")

    async def submit(**kwargs):
        submitted.update(kwargs)
        return "provider-task"

    monkeypatch.setattr(visual_submission, "submit_generation_task", submit)
    result = asyncio.run(
        visual_submission.submit_visual_generation(
            visual_submission.VisualGenerationInputs(unused, data_uri, unused),
            provider_kind=provider_kind,
            base_url="https://provider.invalid",
            api_key="test-only",
            model_slug="minimax_h3_zm_u24",
            payload={
                "mode": "reference",
                "prompt": "Use the attached character voice",
                "reference_asset_ids": ["portrait", "scene"],
                "audio_asset_ids": ["voice"],
            },
            owner_user_id="test-application",
        )
    )

    assert result == "provider-task"
    assert reads == [("portrait", "image"), ("scene", "image"), ("voice", "audio")]
    assert submitted["video_content"][-1] == {
        "type": "audio",
        "audio_url": "data:audio/test;base64,AA==",
    }
