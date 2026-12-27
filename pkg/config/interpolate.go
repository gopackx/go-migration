package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// envVarPattern matches ${VAR_NAME} placeholders where VAR_NAME is a valid
// identifier (starts with letter or underscore, followed by alphanumerics or underscores).
var envVarPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// escapePattern matches $${...} escape sequences — a double dollar sign before a brace placeholder.
var escapePattern = regexp.MustCompile(`\$\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// quotedEnvPattern matches a JSON string value that consists entirely of a single
// ${VAR_NAME} placeholder, e.g. "${DB_PORT}". Used to detect cases where the
// resolved value should be unquoted (numbers, booleans, null) for valid JSON.
var quotedEnvPattern = regexp.MustCompile(`"\$\{([A-Za-z_][A-Za-z0-9_]*)\}"`)

// isJSONLiteral reports whether s is a valid JSON number, boolean, or null that
// should appear unquoted in JSON output.
func isJSONLiteral(s string) bool {
	if s == "true" || s == "false" || s == "null" {
		return true
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// InterpolateEnv replaces ${VAR_NAME} placeholders in data with the corresponding
// environment variable values. Escaped sequences ($${VAR_NAME}) are replaced with
// the literal text ${VAR_NAME}. Returns an error listing all unresolved variables.
//
// When a quoted JSON string consists entirely of a single placeholder (e.g.
// "${DB_PORT}") and the resolved value is a number, boolean, or null, the
// surrounding quotes are removed so that the JSON remains valid. For example,
// "port": "${DB_PORT}" with DB_PORT=5433 becomes "port": 5433.
//
// Deprecated: the values are inserted as plain text, so one that consists of
// digits loses its quotes even where a string is expected, and one containing
// a quote or a backslash breaks the document. Load does not have these limits.
func InterpolateEnv(data []byte) ([]byte, error) {
	s := string(data)

	// Step 1: Replace escape sequences $${VAR} with a temporary sentinel that
	// won't be matched by the interpolation regex.
	const sentinel = "\x00ESCAPED_ENV\x00"
	type escapedEntry struct {
		varName string
	}
	var escaped []escapedEntry

	s = escapePattern.ReplaceAllStringFunc(s, func(match string) string {
		sub := escapePattern.FindStringSubmatch(match)
		escaped = append(escaped, escapedEntry{varName: sub[1]})
		return fmt.Sprintf("%s%d%s", sentinel, len(escaped)-1, sentinel)
	})

	// Step 2: Handle quoted standalone placeholders ("${VAR}") first.
	// If the env value is a JSON literal (number, bool, null), strip the quotes.
	var unresolved []string
	s = quotedEnvPattern.ReplaceAllStringFunc(s, func(match string) string {
		sub := quotedEnvPattern.FindStringSubmatch(match)
		varName := sub[1]
		val, ok := os.LookupEnv(varName)
		if !ok {
			unresolved = append(unresolved, varName)
			return match
		}
		if isJSONLiteral(val) {
			return val // unquoted: "port": 5433
		}
		return `"` + val + `"` // keep as string: "host": "localhost"
	})

	// Step 3: Replace remaining ${VAR} placeholders (inside larger strings or unquoted).
	s = envVarPattern.ReplaceAllStringFunc(s, func(match string) string {
		sub := envVarPattern.FindStringSubmatch(match)
		varName := sub[1]
		if val, ok := os.LookupEnv(varName); ok {
			return val
		}
		for _, u := range unresolved {
			if u == varName {
				return match
			}
		}
		unresolved = append(unresolved, varName)
		return match
	})

	// Step 4: Restore escaped sequences to literal ${VAR_NAME}.
	for i, entry := range escaped {
		placeholder := fmt.Sprintf("%s%d%s", sentinel, i, sentinel)
		s = strings.Replace(s, placeholder, "${"+entry.varName+"}", 1)
	}

	if len(unresolved) > 0 {
		return nil, fmt.Errorf("unresolved environment variables: %s", strings.Join(unresolved, ", "))
	}

	return []byte(s), nil
}

// lookupFunc looks up a variable, like os.LookupEnv.
type lookupFunc func(name string) (string, bool)

// missingVars collects the names of unset variables, each one once.
type missingVars []string

func (m *missingVars) add(name string) {
	for _, n := range *m {
		if n == name {
			return
		}
	}
	*m = append(*m, name)
}

func (m missingVars) err() error {
	if len(m) == 0 {
		return nil
	}
	return fmt.Errorf("unresolved environment variables: %s", strings.Join(m, ", "))
}

// placeholder is one ${NAME}, or $${NAME} when escaped, found in a JSON text.
type placeholder struct {
	text     string // as written
	name     string
	escaped  bool
	inString bool // inside a JSON string, as opposed to a bare value
}

// placeholderPrefix matches a placeholder or its escaped form at the start of
// the input.
var placeholderPrefix = regexp.MustCompile(`^(\$?)\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// rewritePlaceholders replaces every placeholder in a JSON text with the
// result of fn and leaves everything else as it is.
func rewritePlaceholders(data []byte, fn func(placeholder) string) []byte {
	var out bytes.Buffer
	inString := false
	for i := 0; i < len(data); {
		switch c := data[i]; {
		case c == '$':
			if m := placeholderPrefix.FindSubmatch(data[i:]); m != nil {
				out.WriteString(fn(placeholder{
					text:     string(m[0]),
					name:     string(m[2]),
					escaped:  len(m[1]) > 0,
					inString: inString,
				}))
				i += len(m[0])
				continue
			}
		case c == '\\' && inString && i+1 < len(data):
			// An escape sequence: a quote after the backslash does not end the
			// string.
			out.Write(data[i : i+2])
			i += 2
			continue
		case c == '"':
			inString = !inString
		}
		out.WriteByte(data[i])
		i++
	}
	return out.Bytes()
}

// interpolateJSON replaces the ${NAME} placeholders in a JSON text. Inside a
// string the value is escaped, so the string holds exactly the value whatever
// it contains; as a bare value ("port": ${DB_PORT}) it is inserted as it is.
func interpolateJSON(data []byte, lookup lookupFunc) ([]byte, error) {
	var missing missingVars
	out := rewritePlaceholders(data, func(p placeholder) string {
		if p.escaped {
			return p.text[1:]
		}
		val, ok := lookup(p.name)
		if !ok {
			missing.add(p.name)
			return p.text
		}
		if !p.inString {
			return val
		}
		quoted, _ := json.Marshal(val) // a string always marshals
		return string(quoted[1 : len(quoted)-1])
	})
	if err := missing.err(); err != nil {
		return nil, err
	}
	return out, nil
}

// anyPlaceholder matches ${NAME} and the escaped $${NAME}.
var anyPlaceholder = regexp.MustCompile(`\$?\$\{[A-Za-z_][A-Za-z0-9_]*\}`)

// expandPlaceholders replaces the ${NAME} placeholders in a plain string.
func expandPlaceholders(s string, lookup lookupFunc, missing *missingVars) string {
	return anyPlaceholder.ReplaceAllStringFunc(s, func(match string) string {
		if strings.HasPrefix(match, "$$") {
			return match[1:]
		}
		name := match[2 : len(match)-1]
		val, ok := lookup(name)
		if !ok {
			missing.add(name)
			return match
		}
		return val
	})
}
