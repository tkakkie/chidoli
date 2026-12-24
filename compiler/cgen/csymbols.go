package cgen

import (
	"fmt"
	"regexp"
	"strings"
)

type runtimeMacro struct {
	params []string
	names  []string
}

// Runtime functions put their return type and name on the first line of
// the declaration. Function-like macros use the same layout; their names
// can paste a parameter to a prefix or suffix.
var runtimeFunction = regexp.MustCompile(`^(?:[a-zA-Z_][a-zA-Z_0-9#]* +|__attribute__\(\([a-z_]+\)\) +)+\**([a-zA-Z_][a-zA-Z_0-9#]*)\(`)
var runtimeMacroHead = regexp.MustCompile(`^#define ([A-Z_0-9]+)\(([^)]*)\) \\$`)
var runtimeMacroCall = regexp.MustCompile(`^([A-Z_0-9]+)\((.*)\)$`)

func (g *generator) collectRuntimeSymbols(parts ...string) {
	g.runtimeMacros = make(map[string]runtimeMacro)
	for _, part := range parts {
		var macro string
		for line := range strings.Lines(part) {
			line = strings.TrimSuffix(line, "\n")
			if macro != "" {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "static ") {
					if name := runtimeFunctionName(trimmed); name != "" {
						def := g.runtimeMacros[macro]
						def.names = append(def.names, name)
						g.runtimeMacros[macro] = def
					}
				}
				if !strings.HasSuffix(line, "\\") {
					macro = ""
				}
				continue
			}
			if line == "" {
				continue
			}
			first, last := line[0], line[len(line)-1]
			if first == '#' {
				if last == '\\' && strings.HasPrefix(line, "#define ") {
					if head := runtimeMacroHead.FindStringSubmatch(line); head != nil {
						macro = head[1]
						g.runtimeMacros[macro] = runtimeMacro{params: strings.Split(head[2], ",")}
					}
				}
				continue
			}
			upper := first >= 'A' && first <= 'Z'
			if last == ')' && (upper || first == '_' || first >= '0' && first <= '9') {
				if call := runtimeMacroCall.FindStringSubmatch(line); call != nil {
					g.runtimeMacroSymbols(call[1], strings.Split(call[2], ","))
					continue
				}
			}
			if upper || first == '_' || first >= 'a' && first <= 'z' {
				if name := runtimeFunctionName(line); name != "" {
					g.runtimeSymbols[name] = true
				}
			}
		}
	}
}

func runtimeFunctionName(line string) string {
	if strings.IndexByte(line, '(') < 0 {
		return ""
	}
	match := runtimeFunction.FindString(line)
	if match == "" {
		return ""
	}
	// The match ends in the name and its opening parenthesis. A space or
	// pointer asterisk separates the name from the return type.
	return match[strings.LastIndexAny(match, " *")+1 : len(match)-1]
}

func (g *generator) runtimeMacroSymbols(name string, args []string) {
	macro := g.runtimeMacros[name]
	for _, pattern := range macro.names {
		parts := strings.Split(pattern, "##")
		for i, param := range macro.params {
			for j, part := range parts {
				if part == strings.TrimSpace(param) {
					parts[j] = strings.TrimSpace(args[i])
				}
			}
		}
		g.runtimeSymbols[strings.Join(parts, "")] = true
	}
}

func (g *generator) emitRuntimeMacro(name string, args ...string) {
	g.runtimeMacroSymbols(name, args)
	fmt.Fprintf(&g.types, "%s(%s)\n", name, strings.Join(args, ", "))
}
