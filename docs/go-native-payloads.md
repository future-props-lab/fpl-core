# Native service payloads

Protocol 2 is an explicit Go payload. Protocol 1 keeps the existing Python contract. Native manifests bind each of the five service identities to one executable, a web directory, immutable file digests, committed Go/Kit revisions and optional declared professional engines. Connector registration remains lazy. Installing a payload is an explicit settings action.

`native-program.ts` verifies and prepares program files and isolated locked professional-engine environments. `native-installation.ts` owns installation steps and uses injected record/step/start/stop ports; it calls only provider CLI contracts. `runtime-manager.ts` routes the versioned contract and stores private installation receipts. The provider owns business databases, account binding, lifecycle handshakes and save barriers.

Optional `media: {directory: "media/bin", tools: ["ffmpeg", "ffprobe"]}` is limited to Core and Video payloads with a declared professional engine. The complete relocated Mach-O closure and `media/manifest.json` belong to the immutable file inventory. Only the two declared tools receive executable permissions; libraries remain ordinary private files. Program verification checks every digest and both tool executable bits before launch. Engine tool directories come from that verified payload, never Host PATH or a legacy installation record's `toolDirectory`. Undeclared engine overrides in Host environment are removed before applying explicit engine locations.

Lifecycle control and explicit `init`/`connect-core`/`bootstrap-link` setup share `nativeProviderEnvironment`. Removed Host engine overrides are represented by `undefined`, so the process helper's later environment merge cannot restore them. Ordinary Host settings remain available; engine locations require a supported declaration.

A Video engine can additionally declare `export_script: "export_engine.py"`; the file must be in its inventory. Launch maps that exact file to `FPL_VIDEO_EXPORT_ENGINE_SCRIPT`, while the existing frame entry remains `engine.py`. Agent and Video engines are archived as complete committed directories, including their SDK/helper modules and locked dependencies. Missing declarations do not enable a fallback engine or tool search. The workspace candidate builder can supply `--media-tool-directory` to copy, relocate, sign and hash an explicit build-machine FFmpeg input; this source path never becomes an installed runtime path.

An explicit fresh Core install can run `init` and start Core for the browser account form. A private installation intent records an interrupted init; retries inspect provider `status` and do not repeat init against an existing root. Existing roots without that original intent require explicit provider recovery. Four app installs prepare programs only. A user-approved Core grant is passed in a private temporary file to the app's `connect-core` command, which creates and verifies its own root. Account/endpoint receipts and instance identity are checked before recording the connection. Temporary grant files are removed.

New native state is explicitly allocated under the configured storage root's `native-go` directory. An installed Python service cannot silently switch to a fresh Go root; it requires explicit migration. Missing storage, mismatching instances, unconfirmed initialization and changed program files fail while preserving existing state. Program repair stops a bound instance through its provider barrier before changing an engine environment. Starting or status never initializes, upgrades or reads business databases.

Host approval connects services and a Core bridge. It does not create app user Bearers. The setup result offers application entries and reports DSH authorization pending. Users start/enter each app, complete Core SSO, then explicitly authorize that app's DSH card. Plugin detachment retains applications; explicit stop/resume uses the public Go CLI. Native uninstall and business-data migration remain separate provider contracts.

The connector build, public consumer and boundary regressions cover native program-only preparation, explicit Core initialization, idempotent repair, per-app grant binding, retained roots, changed bytes, file/ancestor symlink rejection, media modes, native control validation, setup environment capture and legacy refusal. Synthetic CLI tests are labeled as such. Full packaged native installation in both actual DSH hosts is a separate workspace acceptance item; these unit checks do not declare it complete.


Presentation can declare `kind: "presentation"`, only for
`dsh-presentation-workshop`, with `engines/presentation/engine.py`, its independent
`pyproject.toml`/`uv.lock` and complete committed codec package in the immutable
inventory. The common locked installer prepares its own venv; native launch maps
only those verified package locations to `FPL_PRESENTATION_ENGINE_PYTHON` and
`FPL_PRESENTATION_ENGINE_SCRIPT`. Undeclared Host overrides remain masked for
setup/control and dependency preparation, including a helper's later env merge.
No Host PATH or archived Python application backend supplies a codec fallback.
This declaration enables the existing Go transfer use case's specialist codec;
it does not implement shared thumbnails/rendering or imply all presentation
workflows and real business migration are complete.


A shared image-only engine uses `kind: "media"` and
`engines/media/engine.py` with its own `pyproject.toml`/`uv.lock`. It has no
external tools and is distinct from the optional top-level `media` FFmpeg
closure. The workspace packages this Core-owned source in Presentation and
Thought independently; Presentation therefore has two separately locked engine
environments. Native launch maps only its verified package paths to
`FPL_MEDIA_ENGINE_PYTHON`/`FPL_MEDIA_ENGINE_SCRIPT`; absent declarations mask Host
overrides. The engine declaration does not itself wire a file or publication
HTTP route or authorize an original. Those adapters use the common
`apphost/mediarender` leaf with fresh application-owned source validation.
