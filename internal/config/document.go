package config

import (
	"bytes"
	"os"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// A setting may hold $VAR or ${VAR}, and $$ is a literal $. A secret may hold only
// ${VAR}, and $${ is a literal ${. Any other $ in a secret is part of the password.
var (
	refPattern       = regexp.MustCompile(`\$\$|\$\{[^{}\r\n]+\}|\$[A-Za-z_]\w*`)
	secretRefPattern = regexp.MustCompile(`\$\$\{|\$\{[^{}\r\n]+\}`)
)

// A brace without quotes is YAML syntax inside a flow map or list. While siphon holds
// the file as YAML nodes, two private-use characters stand for the braces of ${VAR}.
var (
	bracedRef = regexp.MustCompile(`\$\{([^{}\r\n]+)\}`)
	hiddenRef = regexp.MustCompile("\\$\ue000([^{}\r\n]+?)\ue001")
)

func hideBraces(text []byte) []byte {
	return bracedRef.ReplaceAll(text, []byte("$$\ue000${1}\ue001"))
}

func showBraces(text []byte) []byte { return hiddenRef.ReplaceAll(text, []byte("$${${1}}")) }

func isSecretKey(key string) bool { return key == "password" || key == "totp_secret" }

func expand(key, s string) string {
	pattern := refPattern
	if isSecretKey(key) {
		pattern = secretRefPattern
	}
	return pattern.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "$$") {
			return m[1:]
		}
		return os.Getenv(strings.Trim(m, "${}"))
	})
}

// escape is the inverse of expand for a value that holds no reference.
func escape(key, s string) string {
	if isSecretKey(key) {
		return strings.ReplaceAll(s, "${", "$${")
	}
	return strings.ReplaceAll(s, "$", "$$")
}

// showAndExpand is expand for a value that hideBraces changed.
func showAndExpand(key, s string) string {
	return expand(key, string(showBraces([]byte(s))))
}

// mapScalars replaces every scalar value under n with fn's result. A mapping key only gets
// its braces back, because it holds no reference.
func mapScalars(n *yaml.Node, key string, fn func(key, s string) string) {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			n.Content[i].Value = string(showBraces([]byte(n.Content[i].Value)))
			mapScalars(n.Content[i+1], n.Content[i].Value, fn)
		}
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			mapScalars(c, key, fn)
		}
	case yaml.ScalarNode:
		v := fn(key, n.Value)
		if v != n.Value && n.Style == 0 && !isSecretKey(key) {
			n.Tag = "" // resolve the type again, so that "port: ${PORT}" is a number
		}
		n.Value = v
	}
}

// child returns the value of key in the mapping n and its index, or nil and -1.
func child(n *yaml.Node, key string) (*yaml.Node, int) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if string(showBraces([]byte(n.Content[i].Value))) == key {
			return n.Content[i+1], i + 1
		}
	}
	return nil, -1
}

func sameNode(a, b *yaml.Node) bool {
	x, errX := yaml.Marshal(a)
	y, errY := yaml.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

// patch writes into source only what differs between before and after. Every other
// value keeps the text of the file, so a reference stays a reference.
func patch(source, before, after *yaml.Node) {
	for i := 0; i+1 < len(after.Content); i += 2 {
		key, value := after.Content[i], after.Content[i+1]
		old, _ := child(before, key.Value)
		if old != nil && sameNode(old, value) {
			continue
		}
		current, at := child(source, key.Value)
		if current != nil && current.Kind == yaml.AliasNode {
			current = current.Alias
		}
		if current != nil && old != nil && current.Kind == yaml.MappingNode && value.Kind == yaml.MappingNode {
			patch(current, old, value)
			continue
		}
		mapScalars(value, key.Value, escape)
		if at >= 0 {
			source.Content[at] = value
			continue
		}
		if len(source.Content) == 0 {
			source.Style = 0 // "{}" becomes a block
		}
		source.Content = append(source.Content, key, value)
	}
	for i := 0; i+1 < len(before.Content); i += 2 {
		name := before.Content[i].Value
		if kept, _ := child(after, name); kept != nil {
			continue
		}
		if _, at := child(source, name); at >= 0 {
			source.Content = append(source.Content[:at-1], source.Content[at+1:]...)
		}
	}
}
