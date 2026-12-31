// What the schema library reports about a file, said in the developer's words: what a key takes,
// with an example, rather than the schema's types and regular expressions.
//
// The library gives, with each problem, the place in the schema of the rule that refused the
// value; that part of the schema holds the rule's pattern, its examples and the keys of a section,
// from which the message is written.
//
// Key responsibilities:
//
//   - Types: "must be a whole number", "must be a size: …, such as 4GB", "must hold keys, each
//     followed by a colon, such as cpu: 2" ([wanted]).
//   - Patterns: each pattern of the schemas in words ([patternPhrases]).
//   - Unknown keys: the closest key the section has, or its keys ([unknownKey]).

package config

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	schemakind "github.com/santhosh-tekuri/jsonschema/v6/kind"

	"caspian/schema"
)

// patternPhrases says what each pattern of the schemas takes, as the end of "… is not …".
var patternPhrases = map[string]string{
	`^[a-z0-9][a-z0-9_-]*$`:   "a name: lower-case letters, digits, - and _, such as project1",
	`^[1-9][0-9]*(MB|GB|TB)$`: "a size: a whole number and MB, GB or TB, without a space, such as 4GB",
	`^[^:]+:/[^:]*$`: "host:guest, a host folder and the absolute path where the VM sees it, " +
		"such as ./docs:/work/docs",
	`^[^:\s]+:[A-Za-z0-9_.-]+$`: `an image's name and version, such as "project1:1"`,
	`^module\.[a-z0-9][a-z0-9._-]*$`: "a module, such as module.gitlab.api; `caspian config defaults` " +
		"lists the built-in ones",
	`^[a-z][a-z0-9_]*$`:             "a parameter's name: lower-case letters, digits and _, starting with a letter",
	`^[1-9][0-9]{0,4}$`:             "a port, such as 8000",
	`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`: "a machine's name, such as ci.example",
	`^[0-9]{1,3}(\.[0-9]{1,3}){3}$`: "an IPv4 address, such as 192.168.1.20",
	`^[A-Za-z_][A-Za-z0-9_]*$`: "a variable's name: letters, digits and _, not starting with a digit, " +
		"such as API_URL",
	`^[0-9A-Za-z._+-]+$`:     `a version: letters, digits, ., _, + and -, such as "1.2.3"`,
	`^[A-Za-z0-9_-]+$`:       "a secret's name: letters, digits, _ and -",
	`^[A-Za-z0-9._-]+$`:      "letters, digits, ., _ and -",
	`^[a-z0-9][a-z0-9._-]*$`: "a module's name: lower-case letters, digits, ., _ and -",

	// A token pasted in their place is never shown: collectProblems says these in words of its own.
	`^\$secret\.[A-Za-z0-9_-]+$`:              "a secret, such as $secret.<name>",
	`^\$secret\.[A-Za-z0-9_-]+\.placeholder$`: "a secret's placeholder, such as $secret.<name>.placeholder",
}

// decodedSchema is the schema as data, to read the part of it that refused a value; it is decoded
// the first time a problem needs it.
var decodedSchema = sync.OnceValue(func() schemaNode { return mustDecode(schema.Caspian) })

// schemaAt returns the part of a schema that a URL of the schema library names, such as
// caspian:///schema/caspian.schema.json#/definitions/size, or nil.
func schemaAt(root schemaNode, url string) schemaNode {
	_, pointer, _ := strings.Cut(url, "#")
	var n any = root
	for _, token := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		if token == "" {
			continue
		}
		token = strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
		switch x := n.(type) {
		case schemaNode:
			n = x[token]
		case []any:
			i, err := strconv.Atoi(token)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			n = x[i]
		default:
			return nil
		}
	}
	node, _ := n.(schemaNode)
	return node
}

// plainProblem says what a value lacks, from the part of the schema that refused it, or the
// library's own words for a problem it does not know.
func plainProblem(e *jsonschema.ValidationError, root schemaNode) string {
	node := schemaAt(root, e.SchemaURL)
	w := schemaWalk{root: root}
	switch k := e.ErrorKind.(type) {
	case *schemakind.Type:
		return wanted(k, node, w)
	case *schemakind.Pattern:
		if phrase, ok := patternPhrases[k.Want]; ok {
			return strconv.Quote(k.Got) + " is not " + phrase
		}
	case *schemakind.Minimum:
		return "must be at least " + k.Want.RatString()
	case *schemakind.Maximum:
		return "must be at most " + k.Want.RatString()
	case *schemakind.Required:
		return "needs the key " + strings.Join(k.Missing, " and ")
	case *schemakind.Enum:
		values := make([]string, len(k.Want))
		for i, v := range k.Want {
			values[i] = fmt.Sprint(v)
		}
		text := strconv.Quote(fmt.Sprint(k.Got)) + " is not one of " + strings.Join(values, ", ")
		if close := closestKey(fmt.Sprint(k.Got), values); close != "" {
			text += "; did you mean " + close + "?"
		}
		return text
	}
	return e.ErrorKind.LocalizedString(messages)
}

// wanted says what a key takes when its value has the wrong type: the pattern's words when it has
// one, such as a size, and otherwise the type, with an example when the schema gives one.
func wanted(k *schemakind.Type, node schemaNode, w schemaWalk) string {
	if pattern, ok := node["pattern"].(string); ok {
		if phrase, ok := patternPhrases[pattern]; ok {
			return "must be " + phrase
		}
	}
	types := slices.DeleteFunc(slices.Clone(k.Want), func(t string) bool { return t == "null" })
	if slices.Contains(types, "object") {
		text := "must hold keys, each followed by a colon"
		if example := keyExample(node, w); example != "" {
			text += ", such as " + example
		}
		return text
	}
	words := map[string]string{"integer": "a whole number", "number": "a number", "string": "a text",
		"boolean": "true or false", "array": "a list in brackets"}
	var parts []string
	for _, t := range types {
		parts = append(parts, cmp.Or(words[t], t))
	}
	text := "must be " + strings.Join(parts, " or ")
	if examples, ok := node["examples"].([]any); ok && len(examples) > 0 {
		text += ", such as " + exampleText(examples[0])
	}
	return text
}

// keyExample returns the first key of a section with an example of its value, such as "cpu: 2",
// or its name alone.
func keyExample(node schemaNode, w schemaWalk) string {
	keys := w.propertyOrder(node)
	if len(keys) == 0 {
		return ""
	}
	if child := w.resolve(w.child(node, keys[0])); child != nil {
		if examples, ok := child["examples"].([]any); ok && len(examples) > 0 {
			if _, section := examples[0].(schemaNode); !section {
				return keys[0] + ": " + exampleText(examples[0])
			}
		}
	}
	return keys[0] + ": …"
}

// exampleText writes an example's value as it reads in a file: a list in brackets.
func exampleText(v any) string {
	if items, ok := v.([]any); ok {
		parts := make([]string, len(items))
		for i, item := range items {
			parts[i] = fmt.Sprint(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprint(v)
}

// unknownKey says that a section has no such key, with what the developer most likely means: the
// project's key, which an instance's section cannot change; a key of the section a letter or two
// away; the section below where the key goes; or the section's keys. location is the section's
// path, empty at the top of the file.
func unknownKey(location []string, key string, node schemaNode, root schemaNode) string {
	w := schemaWalk{root: root}
	where := strings.Join(location, ".")
	text := where + " has no key " + key
	if where == "" {
		text = "there is no key " + key + " at the top of the file"
	}
	if len(location) >= 2 && location[0] == "instances" {
		top := root
		for _, k := range location[2:] {
			top = w.child(top, k)
		}
		if top != nil && w.child(top, key) != nil {
			return text + ": " + key + " is the project's, and an instance's section changes only what may " +
				"differ between instances"
		}
	}
	keys := w.propertyOrder(node)
	if close := closestKey(key, keys); close != "" {
		return text + "; did you mean " + close + "?"
	}
	// A key that a section below names, not one of its entries, which take any name.
	for _, k := range keys {
		if child := w.child(node, k); child != nil && slices.Contains(w.propertyOrder(child), key) {
			return text + "; it goes under " + k + ", as " + k + ": " + key + ": …"
		}
	}
	if len(keys) > 0 && len(keys) <= 15 {
		return text + "; the keys here are " + strings.Join(keys, ", ")
	}
	return text
}

// closestKey returns the key that is at most two letters from a mistyped one, the closest first,
// or "".
func closestKey(key string, keys []string) string {
	best, bestDistance := "", 3
	for _, k := range keys {
		if d := editDistance(strings.ToLower(key), k); d < bestDistance {
			best, bestDistance = k, d
		}
	}
	return best
}

// editDistance returns how many letters to add, remove or replace to turn a into b.
func editDistance(a, b string) int {
	previous := make([]int, len(b)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(a); i++ {
		current := make([]int, len(b)+1)
		current[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous = current
	}
	return previous[len(b)]
}
