# Function source bundle

Run `layers functions build --code title` in a starter checkout. The extension’s `.layers/bundle.json` is the input to hosted compilation. Its `source_code` matches `.layers/function.js`. The local dependency graph stays on the developer machine.

| Field | Contract |
| --- | --- |
| `type` | `calculated_attribute` |
| `source_code` | Up to 65,536 UTF-8 bytes of self-contained JavaScript with one synchronous top-level `function main(input)`. The CLI bundles static imports from TypeScript or JavaScript. |
| `input_query` | Trimmed GraphQL selection, up to 8,192 characters |
| `output_schema` | Up to 32 uniquely named fields. Each declares a type and optional `nullable` flag, which defaults to true. |
| `git_sha` | Optional revision for staged source |

Datahub's `ComputedAttributeCompiler::compileUserFunction` parses the source, adds the entry points and produces the hosted Wasm artifact. Export only `main` in your project. Keep functions synchronous and self-contained. Hosted compilation performs additional language checks and remains authoritative for deployment.

## Fixture contract

- `*.input.json` supplies one input. The corresponding `*.expected.json` contains the validated value. A one-field schema flattens its named field. A bare scalar is also accepted.
- `*.batch.input.json` supplies an array. The hosted `mainBatch` wrapper serializes each result immediately before calling `main` for the next item. Local tests follow that order. An undefined result becomes JSON null.
- Prefer returning the declared type. Numeric strings can become numbers, and scalar values can become strings. A boolean field requires a boolean. A non-nullable field rejects missing or null results.
- `layers functions dev` rebuilds on edits to imported code, including transitive modules. Fixture edits reuse the last build. A build failure prevents execution of stale code.

## Reproduce the comparison

From a fresh starter checkout, run `npm ci --ignore-scripts`, `layers functions check --all` and `layers functions build --code title`. Compare the same bundle and inputs on both sides. The starter covers an imported helper, missing title, and batch order. The CLI tests add a reused output object, invalid shapes, scalar coercion and compiler errors.

For a hosted comparison, compile the exact source from the JSON bundle, invoke the matching entry point and apply the same schema to each decoded result. Compare decoded JSON values with the expected files. An array returned for a string field should fail validation. Async entry points and malformed declarations should fail compilation. A local pass cannot establish hosted instruction usage or availability of every JavaScript API.
