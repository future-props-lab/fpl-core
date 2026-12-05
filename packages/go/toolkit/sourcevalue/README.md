# Source JSON scalar conversion

`Integer`, `Float`, and `Bool` implement the explicitly typed lax JSON scalar
entry of the maintained Python 3.13.15 / Pydantic 2.14.4 contracts. They return
`(value, accepted)` and never walk objects, supply defaults, enforce a model's
field bounds, open files, or change the original request. Callers decode with
`json.Decoder.UseNumber`, select declared fields and separately enforce their
own nullable/default/range rules. Arbitrary dynamic JSON must remain untouched.

Integer tokens retain arbitrary integer precision within the pinned parser's
budget. Tokens containing a decimal/exponent undergo Source binary64 conversion
before a typed integer check. Typed finite floats retain Source JSON float
spelling. This is deliberate compatibility for these contracts, not a general
normalization policy or a substitute for full Pydantic validation.

The 278 expected values come from the actual pinned TypeAdapters. The fixture
records the upstream dependency lock SHA; Kit tests do not read another repo.
Maintenance can rerun `testdata/typed_primitive_vectors.py --source-lock <uv.lock>`
under that exact environment and review the resulting fixture. A different
Source contract/version requires an explicit compatibility review.
