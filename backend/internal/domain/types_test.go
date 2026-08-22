package domain

import (
	"net"
	"testing"
)

// TestIPAddressScan is a regression test.
//
// The field was originally *net.IP, which compiles, inserts correctly, and then
// fails at runtime the first time a row is read back:
//
//	sql: Scan error on column "ip_address": unsupported Scan,
//	storing driver.Value type string into type *net.IP
//
// The effect was that every refresh token lookup failed, so no session could
// ever be renewed — a defect invisible to the compiler and to any test that
// only writes rows. This test reads back every form the driver may hand over.
func TestIPAddressScan(t *testing.T) {
	tests := []struct {
		name  string
		input any
		want  string
	}{
		{"ipv4 string", "192.0.2.1", "192.0.2.1"},
		{"ipv4 bytes", []byte("192.0.2.1"), "192.0.2.1"},
		{"ipv6 string", "2001:db8::1", "2001:db8::1"},
		{"ipv4 loopback", "127.0.0.1", "127.0.0.1"},
		{"ipv6 loopback", "::1", "::1"},
		// Postgres returns an inet value with its netmask in some contexts.
		{"ipv4 with netmask", "192.0.2.1/32", "192.0.2.1"},
		{"ipv6 with netmask", "2001:db8::1/128", "2001:db8::1"},
		{"native net.IP", net.ParseIP("198.51.100.7"), "198.51.100.7"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var address IPAddress

			if err := address.Scan(tc.input); err != nil {
				t.Fatalf("Scan(%v) failed: %v", tc.input, err)
			}
			if got := address.String(); got != tc.want {
				t.Errorf("Scan(%v) = %s, want %s", tc.input, got, tc.want)
			}
		})
	}
}

// TestIPAddressScanNull checks that a NULL inet column becomes an absent
// address rather than an error.
func TestIPAddressScanNull(t *testing.T) {
	var address IPAddress

	if err := address.Scan(nil); err != nil {
		t.Fatalf("Scan(nil) failed: %v", err)
	}
	if address.IP != nil {
		t.Errorf("Scan(nil) produced %v, want nil", address.IP)
	}
	if got := address.String(); got != "" {
		t.Errorf("String() on a null address = %q, want empty", got)
	}
}

// TestIPAddressScanRejectsGarbage checks that a corrupt value fails loudly
// rather than silently producing a zero address.
func TestIPAddressScanRejectsGarbage(t *testing.T) {
	for _, input := range []any{"not-an-ip", "999.999.999.999", "", 42} {
		var address IPAddress
		if err := address.Scan(input); err == nil {
			t.Errorf("Scan(%v) succeeded, want an error", input)
		}
	}
}

// TestIPAddressRoundTrip checks the write side against the read side.
func TestIPAddressRoundTrip(t *testing.T) {
	original := NewIPAddress(net.ParseIP("203.0.113.42"))

	value, err := original.Value()
	if err != nil {
		t.Fatalf("Value failed: %v", err)
	}

	var scanned IPAddress
	if err := scanned.Scan(value); err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if !scanned.IP.Equal(original.IP) {
		t.Errorf("round trip produced %s, want %s", scanned.String(), original.String())
	}
}

// TestNewIPAddressNil checks that an absent address stays absent instead of
// becoming an empty string in the database.
func TestNewIPAddressNil(t *testing.T) {
	if address := NewIPAddress(nil); address != nil {
		t.Errorf("NewIPAddress(nil) = %v, want nil", address)
	}

	var absent *IPAddress
	if got := absent.String(); got != "" {
		t.Errorf("String() on a nil pointer = %q, want empty", got)
	}
}

// TestJSONMapRoundTrip checks the jsonb interop used by audit metadata.
func TestJSONMapRoundTrip(t *testing.T) {
	original := JSONMap{"merchant": "Blue Bottle", "amount": "109.37", "retries": float64(2)}

	value, err := original.Value()
	if err != nil {
		t.Fatalf("Value failed: %v", err)
	}

	var scanned JSONMap
	if err := scanned.Scan(value); err != nil {
		t.Fatalf("Scan failed: %v", err)
	}

	if scanned.GetString("merchant") != "Blue Bottle" {
		t.Errorf("merchant = %q, want Blue Bottle", scanned.GetString("merchant"))
	}
	if len(scanned) != len(original) {
		t.Errorf("round trip has %d keys, want %d", len(scanned), len(original))
	}
}

// TestJSONMapNullBecomesEmpty checks that a NULL jsonb column yields a usable
// empty map rather than a nil that panics on first write.
func TestJSONMapNullBecomesEmpty(t *testing.T) {
	var metadata JSONMap

	if err := metadata.Scan(nil); err != nil {
		t.Fatalf("Scan(nil) failed: %v", err)
	}
	if metadata == nil {
		t.Fatal("Scan(nil) left the map nil")
	}

	metadata.Set("key", "value")
	if metadata.GetString("key") != "value" {
		t.Error("could not write to a map scanned from NULL")
	}

	// A nil map must still marshal to an empty object, since the columns are
	// NOT NULL DEFAULT '{}'.
	var absent JSONMap
	value, err := absent.Value()
	if err != nil {
		t.Fatalf("Value on a nil map failed: %v", err)
	}
	if string(value.([]byte)) != "{}" {
		t.Errorf("nil map encoded as %s, want {}", value)
	}
}
