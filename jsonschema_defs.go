package serpent

import (
	"net"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"
)

const (
	schemaKeyDefs           = "$defs"
	schemaKeyRef            = "$ref"
	schemaDefsPointerPrefix = "#/" + schemaKeyDefs + "/"

	schemaDefDuration   = "duration"
	schemaDefGoDuration = "goDuration"
	schemaDefHostPort   = "hostPort"
	schemaDefURL        = "url"
	schemaDefRegexp     = "goRegexp"
	schemaDefUUID       = "uuid"
	schemaDefEmail      = "email"
	schemaDefIP         = "ip"
	schemaDefCIDR       = "cidr"
	schemaDefHostname   = "hostname"
	schemaDefDateTime   = "dateTime"

	durationSchemaNumber  = `(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)`
	hostPortSchemaPattern = `^(?:\[[^\[\]]*\]|[^:\[\]]*):[^:\[\]]*$`
	uuidSchemaPattern     = `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`
	ipv4SchemaOctet       = `(?:25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])`
	ipv4SchemaAddress     = `(?:` + ipv4SchemaOctet + `\.){3}` + ipv4SchemaOctet
	cidrSchemaPattern     = `^(?:` + ipv4SchemaAddress + `/(?:3[0-2]|[12]?[0-9])|[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]*/(?:12[0-8]|1[01][0-9]|[1-9]?[0-9]))$`
	hostnameSchemaLabel   = `[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?`
	hostnameSchemaPattern = `^` + hostnameSchemaLabel + `(?:\.` + hostnameSchemaLabel + `)*$`
	hostnameMaxLength     = 253
)

// Units are listed in the descending order the patterns require
// str2duration (serpent.Duration) adds days and weeks to the time.ParseDuration units.
var (
	goDurationSchemaUnits   = []string{"h", "m", "s", "ms", "ns"}
	durationSchemaUnits     = append([]string{"w", "d"}, goDurationSchemaUnits...)
	durationSchemaPattern   = durationPattern(durationSchemaUnits)
	goDurationSchemaPattern = durationPattern(goDurationSchemaUnits)
)

func durationPattern(units []string) string {
	var pattern strings.Builder
	pattern.WriteString(`^(?:0|`)
	for _, unit := range units {
		pattern.WriteString(`(?:` + durationSchemaNumber + unit + `)?`)
	}
	pattern.WriteString(`)$`)
	return pattern.String()
}

var schemaDefFactories = map[string]func() map[string]any{
	schemaDefDuration: func() map[string]any {
		return map[string]any{
			"type":      []string{"string", "integer"},
			"minLength": 1,
			"pattern":   durationSchemaPattern,
			"minimum":   0,
			"maximum":   0,
		}
	},
	schemaDefGoDuration: func() map[string]any {
		return map[string]any{"type": "string", "minLength": 1, "pattern": goDurationSchemaPattern}
	},
	schemaDefHostPort: func() map[string]any {
		return map[string]any{"type": "string", "pattern": hostPortSchemaPattern}
	},
	schemaDefURL: func() map[string]any {
		return map[string]any{"type": []string{"string", "null"}, "format": "uri-reference"}
	},
	schemaDefRegexp: func() map[string]any {
		return map[string]any{"type": []string{"string", "null"}, "description": "Go RE2 regular expression syntax."}
	},
	schemaDefUUID: func() map[string]any {
		return map[string]any{"type": "string", "format": "uuid", "pattern": uuidSchemaPattern}
	},
	schemaDefEmail: func() map[string]any {
		return map[string]any{"type": "string", "format": "email"}
	},
	schemaDefIP: func() map[string]any {
		return map[string]any{"type": "string", "anyOf": []any{map[string]any{"format": "ipv4"}, map[string]any{"format": "ipv6"}}}
	},
	schemaDefCIDR: func() map[string]any {
		return map[string]any{"type": "string", "pattern": cidrSchemaPattern}
	},
	schemaDefHostname: func() map[string]any {
		return map[string]any{"type": "string", "format": "hostname", "maxLength": hostnameMaxLength, "pattern": hostnameSchemaPattern}
	},
	schemaDefDateTime: func() map[string]any {
		return map[string]any{"type": "string", "format": "date-time"}
	},
}

// schemaDefTypes maps Go types that appear inside Struct[T] payloads to the def
// describing their YAML form.
var schemaDefTypes = map[reflect.Type]string{
	reflect.TypeFor[time.Duration](): schemaDefGoDuration,
	reflect.TypeFor[time.Time]():     schemaDefDateTime,
	reflect.TypeFor[netip.Addr]():    schemaDefIP,
	reflect.TypeFor[net.IP]():        schemaDefIP,
	reflect.TypeFor[netip.Prefix]():  schemaDefCIDR,
	reflect.TypeFor[Duration]():      schemaDefDuration,
	reflect.TypeFor[HostPort]():      schemaDefHostPort,
	reflect.TypeFor[URL]():           schemaDefURL,
	reflect.TypeFor[Regexp]():        schemaDefRegexp,
	reflect.TypeFor[UUID]():          schemaDefUUID,
	reflect.TypeFor[Email]():         schemaDefEmail,
	reflect.TypeFor[IP]():            schemaDefIP,
	reflect.TypeFor[CIDR]():          schemaDefCIDR,
	reflect.TypeFor[Hostname]():      schemaDefHostname,
}

func (b *schemaBuilder) ref(name string) map[string]any {
	if b.uses == nil {
		b.uses = map[string]bool{}
	}
	b.uses[name] = true
	return map[string]any{schemaKeyRef: schemaDefsPointerPrefix + name}
}

func (b *schemaBuilder) defs() map[string]any {
	names := make([]string, 0, len(b.uses))
	for name := range b.uses {
		names = append(names, name)
	}
	slices.Sort(names)
	defs := make(map[string]any, len(names))
	for _, name := range names {
		defs[name] = schemaDefFactories[name]()
	}
	return defs
}
