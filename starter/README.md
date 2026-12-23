# Your first Layers Function

Turn a product title like `"  Cotton tee  "` into `"COTTON TEE"`. A missing title returns an empty string. The starter includes examples for one product, a batch and a missing value.

[Install the CLI](https://docs.uselayers.com/developers/functions/quickstart) · [Write a second extension](https://docs.uselayers.com/developers/functions/authoring) · [Test with products](https://docs.uselayers.com/developers/functions/testing) · [Import live code](https://docs.uselayers.com/developers/functions/stores#pull-a-live-function) · [Release safely](https://docs.uselayers.com/developers/functions/releases) · [Set up CI](https://docs.uselayers.com/developers/functions/ci)

## Run it with Node.js

Use Node.js 22 and npm. From a trusted checkout, run these commands. No store, CLI or API credentials are needed.

```sh
npm ci --ignore-scripts
npm run typecheck
npm run example
```

The example compiles the title Function and checks its outputs against JSON files. Try changing `extensions/title/text.ts` to lowercase the title. Run the example again to see which expectations fail, then change the expected values or restore the original behavior. Node runs your code with your local permissions.

## Develop with the Layers CLI

With Git and `layers` installed, run these from the project root. Use Ctrl+C to stop the watcher.

```sh
layers doctor
npm test
layers functions benchmark --code title --iterations 10
layers functions dev --code title
```

`npm test` runs `layers functions check --all`. For CI use `layers functions check --all --json`. The CLI checks every extension, including fixtures and generated types. The Node example only checks the bundled title sample. Update or remove the example script and workflow step if you rename that sample.

## Change the contract

Work in `extensions/title`. Set `type = "calculated_attribute"` and `code = "title"` in `layers.function.toml`. The type selects the Function contract. For a new attribute, the code becomes `calculated.title`. Edit `input.graphql` to select product fields, `schema.json` to describe the result and `index.ts` to implement the synchronous named export `main`. Keep imports local. The hosted compiler disallows loops, recursion, async code and network calls. Use array methods for iteration.

`layers functions typegen` generates `generated.d.ts` from the selected fields and output schema. The offline sample schema covers common fields. Download the store schema for metafields, analytics and additional product fields. A missing product value can be null. A single scalar field returns the scalar itself. Return arrays directly. Wrap a single object field under its field name. Multiple fields return an object keyed by field name.

`check` regenerates types, runs strict TypeScript checks, bundles imports and compares parsed fixture output. Add pairs of `NAME.input.json` and `NAME.expected.json` under `fixtures/`. For batch tests use `NAME.batch.input.json` and `NAME.batch.expected.json` with arrays.

```sh
layers functions run --input extensions/title/fixtures/example.input.json
layers functions build
layers generate function sale_badge --type calculated_attribute
layers functions check --code sale_badge
```

After generating a second extension, pass `--code CODE` on every extension command. The code in `layers.function.toml` identifies the extension even if you move its directory.

## Connect a store

Replace the store handle and product handle with your own. Select **Manage** for the store during browser login to work with source and deployments.

```sh
STORE=your-store
PRODUCT=your-product
layers login --store "$STORE"
layers stores
layers functions list --store "$STORE"
```

Choose **one** way to connect.

- To create a new inactive attribute, run `layers functions create --store "$STORE" --code title --yes`.
- To connect this sample to an existing Function, set `FUNCTION_ID` to an ID from the list and run `layers functions link --store "$STORE" --id "$FUNCTION_ID" --code title`.
- To start from deployed source instead, run `layers functions pull --store "$STORE" --id "$FUNCTION_ID" --code imported`. Use `--code imported` below and review the downloaded JavaScript before running it.

```sh
layers functions schema --code title
layers functions typegen --code title
layers functions test --code title --products "$PRODUCT" --record
layers functions test --code title
```

Point GraphQL tooling at `extensions/title/.layers/schema.graphql`. Product tests run local code with up to five product handles or IDs. Recordings and store schemas stay in ignored `.layers/` directories. Keep committed fixtures synthetic. Review the linked identifiers before committing. If you have a live version, run `layers functions diff --code title` before deploying.

## Stage, preview and release

```sh
layers functions deploy --code title --wait
layers functions versions list --code title
# Set VERSION to the staged ID from deploy or versions list.
layers functions versions show "$VERSION" --code title
layers functions preview --code title --version "$VERSION" --products "$PRODUCT"
layers functions release --code title --version "$VERSION"
```

Deploy stages one immutable version and returns its ID. Preview runs the hosted version on store products. Local JavaScript tests can differ from hosted execution. Review server diagnostics, timing and input/output sizes before promotion. The source budget is 64 KiB and the hosted artifact budget is 8 MiB. Local checks use a 4 MiB input budget, a 64 KiB output budget and a two-second timeout. The runtime does not expose instruction counts.

The first release command prints the proposed diff and exits with a nonzero status without publishing. Confirm with the current ID from version history, or `none` for the first release. Releasing changes live product computation. A stale current ID stops the update.

```sh
layers functions release --code title --version "$VERSION" --expected-current "$CURRENT" --yes
layers functions versions diff "$PREVIOUS" "$VERSION" --code title
# Only run the following command if you intend to roll back.
layers functions rollback --code title --version "$PREVIOUS" --expected-current "$VERSION" --yes
```

For CI, use a scoped service account with `LAYERS_CLIENT_ID` and `LAYERS_CLIENT_SECRET` from your secret store. Pass `--json` for machine-readable errors. Successful data responses use JSON. Progress goes to stderr. Browser login stores credentials in the system keyring. `layers logout` clears local tokens.
