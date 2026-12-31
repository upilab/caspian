// Walking a file's schema, which is built into the binary.
//
// The checks of a file say what a key takes in the developer's words (problems.go), and the
// project's schema for editors adds the project's names to the schema (projectschema.go); both
// read the schema as maps that keep the order of their keys.
//
// Key responsibilities:
//
//   - Decoding: a schema as maps, lists and values, each map with its keys' order.
//   - Walk: the schema of a key under a section, through $ref, allOf and the schema of free keys.

package config

import (
	"slices"

	"go.yaml.in/yaml/v3"
)

// schemaNode is a part of a JSON Schema.
type schemaNode = map[string]any

// orderKey holds, in each decoded object, the order of its keys, which is the order in which the
// schema writes a section's properties.
const orderKey = "\x00order"

// mustDecode decodes a schema built into the binary, keeping the order of each object's keys; a
// failure is a bug. JSON is YAML, so the YAML library reads it with its order.
func mustDecode(data []byte) schemaNode {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		panic(err)
	}
	return decodeNode(doc.Content[0]).(schemaNode)
}

// decodeNode turns a node of a schema into maps, lists and values; each map holds its keys'
// order under orderKey.
func decodeNode(n *yaml.Node) any {
	switch n.Kind {
	case yaml.MappingNode:
		m := schemaNode{}
		var order []string
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i].Value
			m[key] = decodeNode(n.Content[i+1])
			order = append(order, key)
		}
		m[orderKey] = order
		return m
	case yaml.SequenceNode:
		out := []any{}
		for _, item := range n.Content {
			out = append(out, decodeNode(item))
		}
		return out
	}
	var v any
	if err := n.Decode(&v); err != nil {
		panic(err)
	}
	return v
}

// ordered returns the keys of a decoded map in their order.
func ordered(m schemaNode) []string {
	order, _ := m[orderKey].([]string)
	return order
}

// schemaWalk walks one kind of file's schema.
type schemaWalk struct{ root schemaNode }

// resolve follows a $ref inside the schema.
func (w schemaWalk) resolve(n schemaNode) schemaNode {
	for n != nil {
		ref, ok := n["$ref"].(string)
		if !ok {
			return n
		}
		n = schemaAt(w.root, ref)
	}
	return n
}

// parts returns a node and the nodes of its allOf, each resolved.
func (w schemaWalk) parts(n schemaNode) []schemaNode {
	n = w.resolve(n)
	if n == nil {
		return nil
	}
	out := []schemaNode{n}
	if all, ok := n["allOf"].([]any); ok {
		for _, x := range all {
			if part, ok := x.(schemaNode); ok {
				out = append(out, w.parts(part)...)
			}
		}
	}
	return out
}

// child returns the schema of a key under a node: a named key, or the schema of free keys.
func (w schemaWalk) child(n schemaNode, key string) schemaNode {
	for _, p := range w.parts(n) {
		if props, ok := p["properties"].(schemaNode); ok {
			if c, ok := props[key].(schemaNode); ok {
				return w.resolve(c)
			}
		}
	}
	for _, p := range w.parts(n) {
		if extra, ok := p["additionalProperties"].(schemaNode); ok {
			return w.resolve(extra)
		}
	}
	return nil
}

// propertyOrder returns the properties of a node in the schema's order.
func (w schemaWalk) propertyOrder(n schemaNode) []string {
	var out []string
	for _, p := range w.parts(n) {
		if props, ok := p["properties"].(schemaNode); ok {
			for _, k := range ordered(props) {
				if !slices.Contains(out, k) {
					out = append(out, k)
				}
			}
		}
	}
	return out
}
