# Layers CLI

Build, test and manage versioned Layers Functions. Start locally with synthetic fixtures, then sign in to test real products and stage a version for review.

[Quickstart](https://docs.uselayers.com/developers/functions/quickstart) · [Authoring and types](https://docs.uselayers.com/developers/functions/authoring) · [Testing](https://docs.uselayers.com/developers/functions/testing) · [Stores](https://docs.uselayers.com/developers/functions/stores) · [Releases](https://docs.uselayers.com/developers/functions/releases) · [CI](https://docs.uselayers.com/developers/functions/ci) · [Commands](https://docs.uselayers.com/developers/functions/commands)

## Install with Homebrew

Use Git and Node.js with npm for local projects. Install the CLI from the [Layers tap](https://github.com/Building-Blocks-For-eCommerce/homebrew-tap).

```sh
brew install building-blocks-for-ecommerce/tap/layers
layers version
```

If you installed a beta manually, check `type -a layers` for a copy earlier on your PATH.

## Install a standalone binary

Choose your OS and architecture from [GitHub Releases](https://github.com/Building-Blocks-For-eCommerce/layers-cli/releases). Download the matching binary and `SHA256SUMS` into the same directory. On Apple silicon, for example, run

```sh
grep '  layers-darwin-arm64$' SHA256SUMS | shasum -a 256 -c - &&
  install -m 755 layers-darwin-arm64 /usr/local/bin/layers
layers version
```

Use `amd64` for Intel or x86-64. On Linux substitute `linux` for `darwin`. macOS downloads are unsigned. Use Homebrew if your machine requires a signed download.

Inside a trusted project, run `npm ci --ignore-scripts` and `layers doctor`. The starter pins TypeScript 5.9.3. If the compiler is missing or damaged, restore the project lockfile and repeat the install.

## Build from source

Install Go 1.27, Git and Node.js 22 with npm. From the repository root run the following commands.

```sh
go build -trimpath -o layers .
export PATH="$PWD:$PATH"
```

## Run your first Function

See the [source bundle and fixture contract](docs/source-bundle.md) for local and hosted execution details.

```sh
layers init my-functions
cd my-functions
npm ci --ignore-scripts
layers doctor
layers functions check --all
layers functions run --code title --input extensions/title/fixtures/example.input.json
```

See the [starter guide](starter/README.md) for examples, schema generation, testing, deployment and rollback. Only run projects you trust. Use `layers completion --help` for shell integration.

## Connect a store

Run `layers login --store your-store` and select the stores to connect in your browser. Grant Manage access only where you need source or deployments. The browser returns to a loopback address on this computer. Use `layers status`, `layers stores` and `layers logout` to manage the session. Keep tokens, downloaded schemas and real product data out of Git.

## Find help from the terminal

Use `layers functions COMMAND --help` for flags and examples. In builds from this branch, `layers docs` prints the quickstart URL without opening a browser. Use `layers docs --help` for all topics.

```sh
layers docs testing
layers docs releases
layers functions check --help
```

## Contribute

Run `./check` with Go, a C compiler for race testing, Git, Node.js and npm. Tests use local fixtures and mock services. Do not put credentials or merchant data in issues, tests or pull requests.

## License

[MIT](LICENSE)

Maintainers can build all four standalone downloads and checksums from a local release tag with `scripts/release v0.2.0`. The output goes to `dist/v0.2.0/`.
