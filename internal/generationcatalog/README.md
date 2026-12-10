# Generation parameter declarations

`options.json` is generated from the maintained Source `generation_options`
function with Python 3.13.15 and Pydantic 2.14.4. It contains 18 supported native
image/video model templates, each with temporary uploads configured and absent.
Regenerate or check with `scripts/extract-go-generation-options.py [--check]`.
The document records source and generator hashes; it contains no account state.

The account catalog joins these templates to enabled providers and models. The
public SDK returns parameter declarations only, with a fresh authorization check
after reading. Unsupported native drivers are not advertised. A declaration is
neither a prepared paid request nor permission to access reference files.

`modelhub_parameters.json` pins public declarations for 25 AutoDL video workflows, the two ZEALMAN video workflows
and IndexTTS from World Line. ZEALMAN numeric inputs follow the provider's public
`zealman_rules`. The AutoDL source is identified by its content hash;
example seeds, default media URLs, local paths and channel settings are excluded.
The provider remains responsible for routing and backend translation. Check a
provider update with `python3 scripts/extract-modelhub-input-declarations.py
<model-hub-checkout> --check`; regenerate only after reviewing the changed contract.
`parameter_fields` is the additive public declaration for enum/string/boolean
and numeric controls. U06 and U17 use this declaration on standard connections.
Absent declarations never imply generic resolution or reference limits.

Speech-specific fields are returned in `parameter_models`, preserving the original
image/video `models` kind union. Voice profiles remain owned by the standard
speech provider; uploaded files are retained as inactive in that capability.
