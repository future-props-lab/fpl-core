from __future__ import annotations

from typing import Literal

from pydantic import BaseModel, Field, model_validator

from dsh_core_worker.extracted.contracts.model_service.schemas.model_supplier import ModelSupplierOut
from dsh_core_worker.extracted.contracts.model_service.schemas.provider_types import DEEPSEEK_BASE_URL, ProviderKind
from dsh_core_worker.extracted.contracts.model_service.schemas.provider_urls import zealman_root_url
from dsh_core_worker.extracted.runtime.http.outbound_urls import (
    normalize_provider_base_url,
)

ModelCapability = Literal[
    "speech_synthesis",
    "chat",
    "vision",
    "tools",
    "image_generation",
    "video_generation",
    "video_enhancement",
    "speech_recognition",
    "voice",
    "audio_generation",
]
ModelCategory = Literal[
    "text_generation",
    "other_general",
    "speech_synthesis",
    "speech_recognition",
    "music_generation",
    "video_generation",
    "video_enhancement",
    "image_generation",
    "end_to_end_speech",
]


class ModelEntryIn(BaseModel):
    expected_catalog_revision: int = Field(ge=0)
    slug: str = Field(min_length=1, max_length=160)
    label: str = Field(default="", max_length=160)
    description: str = Field(default="", max_length=255)
    capabilities: list[ModelCapability] = Field(default_factory=lambda: ["chat"])
    categories: list[ModelCategory] = Field(default_factory=list)
    enabled: bool = True


class ModelEntryOut(BaseModel):
    availability: Literal["ready", "not_installed", "stopped", "unsupported_platform", "retired"] = "ready"
    origin: Literal["user", "role_template"] = "user"
    template_key: str | None = None
    managed_fields: list[str] = Field(default_factory=list)
    id: str
    provider_id: str
    slug: str
    label: str
    description: str
    capabilities: list[ModelCapability]
    categories: list[ModelCategory]
    enabled: bool


class ProviderIn(BaseModel):
    expected_catalog_revision: int = Field(ge=0)
    name: str = Field(min_length=1, max_length=120)
    supplier_id: str | None = None
    kind: ProviderKind
    base_url: str = Field(default="", max_length=512)
    api_key: str = ""
    enabled: bool = True

    @model_validator(mode="after")
    def valid_base_url(self) -> ProviderIn:
        if self.kind in {
            "local_qwen_tts",
            "local_zonos_tts",
            "local_relayvsr",
            "local_ffmpeg",
        } and (self.base_url.strip() or self.api_key.strip()):
            raise ValueError("托管本地模型不接受服务地址或 API Key")
        if self.kind == "autodl_video" and not self.base_url.strip():
            self.base_url = "https://www.autodl.art"
        if self.kind == "volcengine_video" and not self.base_url.strip():
            self.base_url = "https://ark.cn-beijing.volces.com/api/v3"
        if self.kind == "deepseek" and not self.base_url.strip():
            self.base_url = DEEPSEEK_BASE_URL
        self.base_url = normalize_provider_base_url(self.base_url)
        if self.kind == "zealman_video":
            self.base_url = zealman_root_url(self.base_url)
        return self


class ProviderOut(BaseModel):
    origin: Literal["user", "role_template"] = "user"
    template_key: str | None = None
    managed_fields: list[str] = Field(default_factory=list)
    id: str
    name: str
    supplier_id: str | None = None
    kind: ProviderKind
    base_url: str
    enabled: bool
    has_api_key: bool
    api_key_hint: str
    models: list[ModelEntryOut]


class ModelCatalogOut(BaseModel):
    default_model_ids: dict[str, str] = Field(default_factory=dict)
    revision: int
    suppliers: list[ModelSupplierOut] = Field(default_factory=list)
    providers: list[ProviderOut]


class ProviderEnabledIn(BaseModel):
    expected_catalog_revision: int = Field(ge=0)
    enabled: bool


class TestModelOut(BaseModel):
    ok: bool
    log_id: str
    output: str
    latency_ms: int


class ProviderMutationOut(BaseModel):
    revision: int
    provider: ProviderOut


class ModelMutationOut(BaseModel):
    revision: int
    model: ModelEntryOut


class DeleteMutationOut(BaseModel):
    deleted: bool
    revision: int


class ModelCategoryOut(BaseModel):
    id: ModelCategory
    label: str
    type: Literal["text", "image", "audio", "video"]
    sub_type: str | None = None


class ModelCategoryListOut(BaseModel):
    items: list[ModelCategoryOut]


class ModelDefaultsIn(BaseModel):
    expected_revision: int = Field(ge=0)
    default_model_ids: dict[ModelCapability, str]
