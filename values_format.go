package serpent

import (
	"encoding/hex"
	"encoding/json"
	"net/mail"
	"net/netip"
	"strings"

	"github.com/spf13/pflag"
	"golang.org/x/xerrors"
	"gopkg.in/yaml.v3"
)

var (
	_ pflag.Value = (*UUID)(nil)
	_ pflag.Value = (*Email)(nil)
	_ pflag.Value = (*IP)(nil)
	_ pflag.Value = (*CIDR)(nil)
	_ pflag.Value = (*Hostname)(nil)
)

const (
	uuidTextLength     = 36
	hostnameLabelLimit = 63
	hostnameMaxLength  = 253
)

var uuidHyphenOffsets = []int{8, 13, 18, 23}

func scalarYAML(s string) (any, error) {
	return yaml.Node{Kind: yaml.ScalarNode, Value: s}, nil
}

// UUID is an RFC 9562 UUID in canonical 8-4-4-4-12 hexadecimal form.
type UUID [16]byte

func UUIDOf(u *[16]byte) *UUID {
	return (*UUID)(u)
}

func (u *UUID) Set(v string) error {
	if len(v) != uuidTextLength {
		return xerrors.Errorf("invalid UUID %q: want %d characters in 8-4-4-4-12 form", v, uuidTextLength)
	}
	for _, offset := range uuidHyphenOffsets {
		if v[offset] != '-' {
			return xerrors.Errorf("invalid UUID %q: want 8-4-4-4-12 form", v)
		}
	}
	var parsed UUID
	if _, err := hex.Decode(parsed[:], []byte(strings.ReplaceAll(v, "-", ""))); err != nil {
		return xerrors.Errorf("invalid UUID %q: %w", v, err)
	}
	*u = parsed
	return nil
}

func (u UUID) String() string {
	text := hex.EncodeToString(u[:])
	return text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
}

func (u UUID) Value() [16]byte {
	return u
}

func (UUID) Type() string {
	return "uuid"
}

func (u *UUID) MarshalYAML() (any, error) {
	return scalarYAML(u.String())
}

func (u *UUID) UnmarshalYAML(n *yaml.Node) error {
	return u.Set(n.Value)
}

func (u UUID) MarshalText() ([]byte, error) {
	return []byte(u.String()), nil
}

func (u *UUID) UnmarshalText(b []byte) error {
	return u.Set(string(b))
}

// Email is a bare RFC 5322 address such as user@example.com. Display names
// and angle brackets are rejected so the value matches JSON Schema "email".
type Email string

func EmailOf(s *string) *Email {
	return (*Email)(s)
}

func (e *Email) Set(v string) error {
	addr, err := mail.ParseAddress(v)
	if err != nil {
		return xerrors.Errorf("invalid email %q: %w", v, err)
	}
	if addr.Name != "" || addr.Address != v {
		return xerrors.Errorf("invalid email %q: want a bare address without a display name", v)
	}
	*e = Email(v)
	return nil
}

func (e Email) String() string {
	return string(e)
}

func (e Email) Value() string {
	return string(e)
}

func (Email) Type() string {
	return "email"
}

func (e *Email) UnmarshalYAML(n *yaml.Node) error {
	return e.Set(n.Value)
}

// IP is an IPv4 or IPv6 address without a zone.
type IP netip.Addr

func IPOf(a *netip.Addr) *IP {
	return (*IP)(a)
}

func (ip *IP) Set(v string) error {
	addr, err := netip.ParseAddr(v)
	if err != nil {
		return xerrors.Errorf("invalid IP address %q: %w", v, err)
	}
	if addr.Zone() != "" {
		return xerrors.Errorf("invalid IP address %q: zones are not supported", v)
	}
	*ip = IP(addr)
	return nil
}

func (ip IP) String() string {
	addr := netip.Addr(ip)
	if !addr.IsValid() {
		return ""
	}
	return addr.String()
}

func (ip IP) Value() netip.Addr {
	return netip.Addr(ip)
}

func (IP) Type() string {
	return "ip"
}

func (ip *IP) MarshalYAML() (any, error) {
	return scalarYAML(ip.String())
}

func (ip *IP) UnmarshalYAML(n *yaml.Node) error {
	return ip.Set(n.Value)
}

func (ip IP) MarshalJSON() ([]byte, error) {
	return json.Marshal(ip.String())
}

// UnmarshalJSON accepts "" as the zero value, because OptionSet JSON includes
// unset options.
func (ip *IP) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	if s == "" {
		*ip = IP{}
		return nil
	}
	return ip.Set(s)
}

// CIDR is an IPv4 or IPv6 network prefix such as 10.0.0.0/8.
type CIDR netip.Prefix

func CIDROf(p *netip.Prefix) *CIDR {
	return (*CIDR)(p)
}

func (c *CIDR) Set(v string) error {
	prefix, err := netip.ParsePrefix(v)
	if err != nil {
		return xerrors.Errorf("invalid CIDR %q: %w", v, err)
	}
	*c = CIDR(prefix)
	return nil
}

func (c CIDR) String() string {
	prefix := netip.Prefix(c)
	if !prefix.IsValid() {
		return ""
	}
	return prefix.String()
}

func (c CIDR) Value() netip.Prefix {
	return netip.Prefix(c)
}

func (CIDR) Type() string {
	return "cidr"
}

func (c *CIDR) MarshalYAML() (any, error) {
	return scalarYAML(c.String())
}

func (c *CIDR) UnmarshalYAML(n *yaml.Node) error {
	return c.Set(n.Value)
}

func (c CIDR) MarshalJSON() ([]byte, error) {
	return json.Marshal(c.String())
}

// UnmarshalJSON accepts "" as the zero value, because OptionSet JSON includes
// unset options.
func (c *CIDR) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	if s == "" {
		*c = CIDR{}
		return nil
	}
	return c.Set(s)
}

// Hostname is an RFC 1123 host name without a trailing dot.
type Hostname string

func HostnameOf(s *string) *Hostname {
	return (*Hostname)(s)
}

func (h *Hostname) Set(v string) error {
	if v == "" || len(v) > hostnameMaxLength {
		return xerrors.Errorf("invalid hostname %q: want 1 to %d characters", v, hostnameMaxLength)
	}
	for label := range strings.SplitSeq(v, ".") {
		if !validHostnameLabel(label) {
			return xerrors.Errorf("invalid hostname %q: label %q must be 1 to %d letters, digits or inner hyphens", v, label, hostnameLabelLimit)
		}
	}
	*h = Hostname(v)
	return nil
}

func validHostnameLabel(label string) bool {
	if label == "" || len(label) > hostnameLabelLimit || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	return !strings.ContainsFunc(label, func(r rune) bool {
		return r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	})
}

func (h Hostname) String() string {
	return string(h)
}

func (h Hostname) Value() string {
	return string(h)
}

func (Hostname) Type() string {
	return "hostname"
}

func (h *Hostname) UnmarshalYAML(n *yaml.Node) error {
	return h.Set(n.Value)
}
