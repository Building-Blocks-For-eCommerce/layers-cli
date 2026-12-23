import type { Input, Output } from "./generated"
import { tidy } from "./text"

export function main(input: Input): Output {
  return tidy(input.title ?? "")
}
