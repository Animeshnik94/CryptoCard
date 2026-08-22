package domain

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"net"
	"strings"
)

// JSONMap is a free-form metadata bag stored in a jsonb column.
//
// It exists for context that is useful to keep but not worth a column of its
// own — a provider's decline code, the merchant's raw category string. It must
// never hold card numbers, tokens or credentials: jsonb is queryable and ends
// up in backups and read replicas like any other column.
type JSONMap map[string]any

// Value implements driver.Valuer, encoding the map as JSON for Postgres.
func (m JSONMap) Value() (driver.Value, error) {
	if m == nil {
		// The columns are NOT NULL DEFAULT '{}', so send an empty object
		// rather than NULL.
		return []byte("{}"), nil
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("domain: encode jsonb: %w", err)
	}
	return encoded, nil
}

// Scan implements sql.Scanner for jsonb columns.
func (m *JSONMap) Scan(value any) error {
	if value == nil {
		*m = JSONMap{}
		return nil
	}

	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return fmt.Errorf("domain: cannot scan %T into JSONMap", value)
	}

	if len(raw) == 0 {
		*m = JSONMap{}
		return nil
	}

	decoded := JSONMap{}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return fmt.Errorf("domain: decode jsonb: %w", err)
	}
	*m = decoded
	return nil
}

// IPAddress is a network address stored in a Postgres inet column.
//
// net.IP cannot be used directly: it has no sql.Scanner, and the driver hands
// back inet values as strings, so scanning one fails at runtime with
// "unsupported Scan, storing driver.Value type string into type *net.IP".
// That failure surfaces only when a row is read back, which is exactly the kind
// of defect that survives a compiling build.
type IPAddress struct {
	net.IP
}

// NewIPAddress wraps a net.IP, returning nil for a nil address so an absent
// value stays absent rather than becoming an empty string.
func NewIPAddress(ip net.IP) *IPAddress {
	if ip == nil {
		return nil
	}
	return &IPAddress{IP: ip}
}

// Value implements driver.Valuer, sending the textual form Postgres expects.
func (a IPAddress) Value() (driver.Value, error) {
	if a.IP == nil {
		return nil, nil
	}
	return a.IP.String(), nil
}

// Scan implements sql.Scanner for inet columns.
func (a *IPAddress) Scan(value any) error {
	if value == nil {
		a.IP = nil
		return nil
	}

	var text string
	switch v := value.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	case net.IP:
		a.IP = v
		return nil
	default:
		return fmt.Errorf("domain: cannot scan %T into IPAddress", value)
	}

	// Postgres may return an inet value with its netmask, e.g. "192.0.2.1/32".
	if index := strings.IndexByte(text, '/'); index >= 0 {
		text = text[:index]
	}

	parsed := net.ParseIP(text)
	if parsed == nil {
		return fmt.Errorf("domain: %q is not a valid IP address", text)
	}

	a.IP = parsed
	return nil
}

// String renders the address, or an empty string when absent.
func (a *IPAddress) String() string {
	if a == nil || a.IP == nil {
		return ""
	}
	return a.IP.String()
}

// Get returns the value stored under key, if present.
func (m JSONMap) Get(key string) (any, bool) {
	value, ok := m[key]
	return value, ok
}

// GetString returns a string value, or "" when absent or of another type.
func (m JSONMap) GetString(key string) string {
	if value, ok := m[key].(string); ok {
		return value
	}
	return ""
}

// Set stores a value, allocating the map when needed so a zero JSONMap is
// usable without ceremony.
func (m *JSONMap) Set(key string, value any) {
	if *m == nil {
		*m = JSONMap{}
	}
	(*m)[key] = value
}

// Merge copies every entry from other, overwriting on conflict.
func (m *JSONMap) Merge(other JSONMap) {
	if len(other) == 0 {
		return
	}
	if *m == nil {
		*m = make(JSONMap, len(other))
	}
	for key, value := range other {
		(*m)[key] = value
	}
}
