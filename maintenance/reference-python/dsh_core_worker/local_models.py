"""Retired local model entry: history remains owned by the existing store.

Local inference and installation now belong to the independent deployment
project. Opening Core never constructs an installer or loads a model.
"""

from .contracts import CoreError
from .standard_retirement import ERROR


class LocalModels:
    def __init__(self, store, resources):
        self.store, self.resources = store, resources

    async def status(self):
        state = self.store.config("local", {"enabled": []})
        return {"revision": state["revision"], "items": []}

    async def manage(self, *_args, **_kwargs):
        raise CoreError(ERROR["message"], ERROR["code"], status=410)

    async def execute(self, *_args, **_kwargs):
        raise CoreError(ERROR["message"], ERROR["code"], status=410)

    async def close(self):
        pass
