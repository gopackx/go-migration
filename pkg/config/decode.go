package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// decodeJSON resolves the placeholders in a JSON config and decodes it into
// cfg. With skipConnections the "connections" section is ignored, including
// any unresolved placeholder in it.
func decodeJSON(data []byte, cfg *Config, skipConnections bool) error {
	if skipConnections {
		var err error
		if data, err = dropJSONConnections(data); err != nil {
			return fmt.Errorf("failed to parse JSON config: %w", err)
		}
	}

	data, err := interpolateJSON(data, os.LookupEnv)
	if err != nil {
		return fmt.Errorf("failed to interpolate env variables in config: %w", err)
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return fmt.Errorf("failed to parse JSON config: %w", err)
	}
	return nil
}

// dropJSONConnections removes the top-level "connections" member.
func dropJSONConnections(data []byte) ([]byte, error) {
	// A bare placeholder ("port": ${DB_PORT}) is not valid JSON yet; quote it
	// so that the document can be parsed.
	data = rewritePlaceholders(data, func(p placeholder) string {
		if p.escaped || p.inString {
			return p.text
		}
		return `"` + p.text + `"`
	})

	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	for key := range top {
		// encoding/json matches keys case-insensitively.
		if strings.EqualFold(key, "connections") {
			delete(top, key)
		}
	}
	return json.Marshal(top)
}

// decodeYAML is decodeJSON for the deprecated YAML format. Placeholders are
// resolved in the parsed document, so a value can contain any character.
func decodeYAML(data []byte, cfg *Config, skipConnections bool) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		// A few layouts only parse once the placeholders are gone, for example
		// an unquoted placeholder in a flow mapping: {host: ${DB_HOST}}.
		text, ierr := InterpolateEnv(data)
		if ierr != nil {
			return fmt.Errorf("failed to interpolate env variables in config: %w", ierr)
		}
		if err := yaml.Unmarshal(text, cfg); err != nil {
			return fmt.Errorf("failed to parse YAML config: %w", err)
		}
		return nil
	}
	if doc.Kind == 0 {
		return nil // empty file
	}

	if skipConnections {
		dropYAMLConnections(&doc)
	}

	var missing missingVars
	interpolateYAML(&doc, os.LookupEnv, &missing)
	if err := missing.err(); err != nil {
		return fmt.Errorf("failed to interpolate env variables in config: %w", err)
	}
	if err := doc.Decode(cfg); err != nil {
		return fmt.Errorf("failed to parse YAML config: %w", err)
	}
	return nil
}

// dropYAMLConnections removes the top-level "connections" entry.
func dropYAMLConnections(doc *yaml.Node) {
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return
	}
	root := doc.Content[0]
	kept := root.Content[:0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "connections" {
			kept = append(kept, root.Content[i], root.Content[i+1])
		}
	}
	root.Content = kept
}

// interpolateYAML resolves the placeholders in every scalar under n.
func interpolateYAML(n *yaml.Node, lookup lookupFunc, missing *missingVars) {
	if n.Kind == yaml.ScalarNode {
		n.Value = expandPlaceholders(n.Value, lookup, missing)
	}
	for _, child := range n.Content {
		interpolateYAML(child, lookup, missing)
	}
}

// connectionText holds the ConnectionConfig fields that decode as they are.
type connectionText struct {
	Driver   string            `yaml:"driver" json:"driver"`
	Host     string            `yaml:"host" json:"host"`
	Database string            `yaml:"database" json:"database"`
	Username string            `yaml:"username" json:"username"`
	Password string            `yaml:"password" json:"password"`
	Options  map[string]string `yaml:"options" json:"options"`
}

// UnmarshalJSON decodes a connection. The numeric fields also accept a string,
// which is what "${DB_PORT}" becomes, and conn_max_lifetime accepts a duration
// such as "5m" as well as a number of nanoseconds.
func (c *ConnectionConfig) UnmarshalJSON(data []byte) error {
	var text connectionText
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	var num struct {
		Port            json.RawMessage `json:"port"`
		MaxOpenConns    json.RawMessage `json:"max_open_conns"`
		MaxIdleConns    json.RawMessage `json:"max_idle_conns"`
		ConnMaxLifetime json.RawMessage `json:"conn_max_lifetime"`
	}
	if err := json.Unmarshal(data, &num); err != nil {
		return err
	}
	return c.set(text, jsonScalar(num.Port), jsonScalar(num.MaxOpenConns),
		jsonScalar(num.MaxIdleConns), jsonScalar(num.ConnMaxLifetime))
}

// UnmarshalYAML is UnmarshalJSON for YAML.
func (c *ConnectionConfig) UnmarshalYAML(node *yaml.Node) error {
	var text connectionText
	if err := node.Decode(&text); err != nil {
		return err
	}
	var num struct {
		Port            yaml.Node `yaml:"port"`
		MaxOpenConns    yaml.Node `yaml:"max_open_conns"`
		MaxIdleConns    yaml.Node `yaml:"max_idle_conns"`
		ConnMaxLifetime yaml.Node `yaml:"conn_max_lifetime"`
	}
	if err := node.Decode(&num); err != nil {
		return err
	}
	return c.set(text, yamlScalar(num.Port), yamlScalar(num.MaxOpenConns),
		yamlScalar(num.MaxIdleConns), yamlScalar(num.ConnMaxLifetime))
}

// set fills c from decoded fields; the numeric ones are still text.
func (c *ConnectionConfig) set(t connectionText, port, maxOpen, maxIdle, lifetime string) error {
	*c = ConnectionConfig{
		Driver:   t.Driver,
		Host:     t.Host,
		Database: t.Database,
		Username: t.Username,
		Password: t.Password,
		Options:  t.Options,
	}
	var err error
	if c.Port, err = parseInt("port", port); err != nil {
		return err
	}
	if c.MaxOpenConns, err = parseInt("max_open_conns", maxOpen); err != nil {
		return err
	}
	if c.MaxIdleConns, err = parseInt("max_idle_conns", maxIdle); err != nil {
		return err
	}
	c.ConnMaxLifetime, err = parseDuration("conn_max_lifetime", lifetime)
	return err
}

// jsonScalar returns the text of a JSON number or string; null and a missing
// field give "".
func jsonScalar(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s // a string, or null
	}
	return string(raw)
}

// yamlScalar is jsonScalar for YAML.
func yamlScalar(n yaml.Node) string {
	if n.Tag == "!!null" {
		return ""
	}
	return n.Value
}

// parseInt parses a whole number; "" means the setting is not set.
func parseInt(field, text string) (int, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number, got %q", field, text)
	}
	return n, nil
}

// parseDuration parses a duration such as "5m", or a number of nanoseconds
// (how a time.Duration is written as a number); "" means not set.
func parseDuration(field, text string) (time.Duration, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return time.Duration(n), nil
	}
	d, err := time.ParseDuration(text)
	if err != nil {
		return 0, fmt.Errorf(`%s must be a duration such as "5m" or "30s", got %q`, field, text)
	}
	return d, nil
}
