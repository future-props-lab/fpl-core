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
