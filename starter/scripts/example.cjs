// Check the starter with Node, even before installing the Layers CLI.
const assert = require("node:assert/strict")
const fs = require("node:fs")
const { main } = require("../.layers/example/extensions/title/index.js")
const schema = require("../extensions/title/schema.json")

// Match the CLI's JSON boundary and projection for named output fields.
function run(input) {
  const result = JSON.parse(JSON.stringify(main(input)))
  if (!schema.length || result === null || typeof result !== "object" || Array.isArray(result)) {
    return result
  }
  const fields = schema.map(({ name }) => [name, result[name] ?? null])
  return fields.length === 1 ? fields[0][1] : Object.fromEntries(fields)
}

const dir = "extensions/title/fixtures"
const read = name => JSON.parse(fs.readFileSync(dir + "/" + name, "utf8"))
const cases = fs.readdirSync(dir).filter(name => name.endsWith(".input.json"))
assert.ok(cases.length, "Add a pair of input and expected fixtures")
for (const file of cases) {
  const input = read(file)
  const actual = file.endsWith(".batch.input.json") ? input.map(run) : run(input)
  assert.deepStrictEqual(actual, read(file.replace(/\.input\.json$/, ".expected.json")), file)
  console.log(file, "→", JSON.stringify(actual))
}
