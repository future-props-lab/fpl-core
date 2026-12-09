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

`modelhub_parameters.json` pins 25 video workflows and the IndexTTS workflow's public parameter and
reference definitions from World Line. It records the provider source hash;
example seeds, default media URLs, local paths and channel settings are excluded.
The provider remains responsible for routing and backend translation. Check a
provider update with `python3 scripts/extract-modelhub-input-declarations.py
<model-hub-checkout> --check`; regenerate only after reviewing the changed contract.
`parameter_fields` is the additive public declaration for enum/string/boolean
and numeric controls. Existing U06/U17 maintained profiles remain available.
Absent declarations never imply generic resolution or reference limits.

Speech-specific fields are returned in `parameter_models`, preserving the original
image/video `models` kind union. Voice profiles remain owned by the standard
speech provider; uploaded files are retained as inactive in that capability.
