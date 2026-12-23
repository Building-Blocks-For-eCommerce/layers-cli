package main

import (
	"fmt"

	"path/filepath"
	"regexp"
	"strings"
)

var graphName = regexp.MustCompile("^[_a-zA-Z][_a-zA-Z0-9]*$")

// The API schema contains store-specific open maps. GraphQL SDL cannot
// express arbitrary fields, so keep the JSON tree for authoritative typegen.
func writeSDL(dir string, schema []node) error {
	var types strings.Builder
	types.WriteString("schema { query: Product }\nscalar JSON\n")
	var render func(string, []node)
	render = func(name string, nodes []node) {
		var fields strings.Builder
		for _, n := range nodes {
			field := n.Path[strings.LastIndex(n.Path, ".")+1:]
			if !graphName.MatchString(field) || strings.HasPrefix(field, "__") {
				continue
			}
			child := name + "_" + field
			typ := map[string]string{"string": "String", "integer": "Int", "number": "Float", "boolean": "Boolean"}[n.Type]
			if typ == "" {
				typ = "JSON"
			}
			if len(n.Children) > 0 {
				render(child, n.Children)
				typ = child
			}
			if n.Type == "array" {
				if field == "tags" || field == "collectionTitles" {
					typ = "String"
				}
				typ = "[" + typ + "]"
			}
			args := []string{}
			for _, arg := range n.Args {
				if !graphName.MatchString(arg.Name) {
					continue
				}
				argType := "String"
				if len(arg.Values) > 0 {
					vals := []string{}
					for _, v := range arg.Values {
						if graphName.MatchString(v) {
							vals = append(vals, v)
						}
					}
					if len(vals) > 0 {
						argType = child + "_" + arg.Name
						fmt.Fprintf(&types, "enum %s { %s }\n", argType, strings.Join(vals, " "))
					}
				}
				if arg.Required {
					argType += "!"
				}
				args = append(args, arg.Name+": "+argType)
			}
			if len(args) > 0 {
				field += "(" + strings.Join(args, ", ") + ")"
			}
			fmt.Fprintf(&fields, "  %s: %s\n", field, typ)
		}
		if fields.Len() == 0 {
			fmt.Fprintf(&types, "scalar %s\n", name)
			return
		}
		fmt.Fprintf(&types, "type %s {\n%s}\n", name, fields.String())
	}
	render("Product", schema)
	return writeProjectFile(filepath.Join(dir, "schema.graphql"), []byte(types.String()), 0600)
}
