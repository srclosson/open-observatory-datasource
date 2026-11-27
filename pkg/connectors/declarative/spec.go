package declarative

import (
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/openobservatory/openobservatory/pkg/connectors"
)

// Spec is a declarative connector definition loaded from YAML.
type Spec struct {
	ID          string          `yaml:"id"`
	Name        string          `yaml:"name"`
	Description string          `yaml:"description"`
	DocsURL     string          `yaml:"docs_url"`
	BaseURL     string          `yaml:"base_url"`
	Defaults    Defaults        `yaml:"defaults"`
	Request     RequestSpec     `yaml:"request"`
	Response    ResponseSpec    `yaml:"response"`
	Metadata    MetadataSpec    `yaml:"metadata"`
	Parameters  []ParameterSpec `yaml:"parameters"`
	Panels      []PanelSpec     `yaml:"panels"`
	Curiosity   string          `yaml:"curiosity"`
}

type Defaults struct {
	CacheTTLSeconds int `yaml:"cache_ttl"`  // default 60
	RateLimit       int `yaml:"rate_limit"` // default 2 (req/s)
	TimeoutSeconds  int `yaml:"timeout"`    // default 10
}

type RequestSpec struct {
	Method  string            `yaml:"method"` // default GET
	Path    string            `yaml:"path"`
	Params  map[string]string `yaml:"params"` // template strings
	Headers map[string]string `yaml:"headers"`
	Body    string            `yaml:"body"`
}

type ResponseSpec struct {
	Format    string               `yaml:"format"` // "json" | "csv" | "geojson"
	List      string               `yaml:"list"`   // optional list path (e.g. items[*])
	Timestamp FieldSpec            `yaml:"timestamp"`
	Value     FieldSpec            `yaml:"value"`
	Labels    map[string]FieldSpec `yaml:"labels"` // labelName -> extraction
}

type FieldSpec struct {
	Path   string `yaml:"path"`
	Format string `yaml:"format"` // timestamps only: "date-iso"|"date"|"epoch"|"epoch-ms"|"yyyyMMddHH"
}

type MetadataSpec struct {
	Unit      string `yaml:"unit"`
	Semantics string `yaml:"semantics"`
	Frequency string `yaml:"frequency"`
}

type ParameterSpec struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Type        string   `yaml:"type"`
	Default     string   `yaml:"default"`
	Options     []string `yaml:"options"`
}

type PanelSpec struct {
	Panel       string                 `yaml:"panel"`
	FieldConfig map[string]interface{} `yaml:"field_config"`
	Reason      string                 `yaml:"reason"`
}

// LoadSpec parses a declarative connector spec from r and validates it.
func LoadSpec(r io.Reader) (*Spec, error) {
	var s Spec
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read spec: %w", err)
	}
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse spec: %w", err)
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// Validate checks required fields, enum values, extraction-path grammar,
// and macro usage in every template string.
func (s *Spec) Validate() error {
	if s.ID == "" {
		return fmt.Errorf("id is required")
	}
	if s.BaseURL == "" {
		return fmt.Errorf("base_url is required")
	}
	if s.Response.Timestamp.Path == "" {
		return fmt.Errorf("response.timestamp.path is required")
	}
	if s.Response.Value.Path == "" {
		return fmt.Errorf("response.value.path is required")
	}
	switch s.Response.Format {
	case "", "json", "csv", "geojson":
	default:
		return fmt.Errorf("unknown response.format %q (want json, csv, or geojson)", s.Response.Format)
	}
	switch s.Metadata.Semantics {
	case "", "gauge", "counter", "event", "geo_point", "distribution":
	default:
		return fmt.Errorf("unknown metadata.semantics %q (want gauge, counter, event, geo_point, or distribution)", s.Metadata.Semantics)
	}
	paths := []string{s.Response.Timestamp.Path, s.Response.Value.Path}
	for _, fs := range s.Response.Labels {
		paths = append(paths, fs.Path)
	}
	for _, p := range paths {
		if _, err := parsePath(p); err != nil {
			return fmt.Errorf("extraction path %q: %v", p, err)
		}
	}
	if err := validateMacros(s.Request.Path); err != nil {
		return fmt.Errorf("request.path: %v", err)
	}
	if err := validateMacros(s.Request.Body); err != nil {
		return fmt.Errorf("request.body: %v", err)
	}
	for name, tmpl := range s.Request.Params {
		if err := validateMacros(tmpl); err != nil {
			return fmt.Errorf("request.params[%s]: %v", name, err)
		}
	}
	for _, p := range s.Parameters {
		if p.Type == "enum" && len(p.Options) == 0 {
			return fmt.Errorf("parameter %q: enum requires options", p.Name)
		}
	}
	return nil
}

// macroTokenRe is the set of template tokens Expand (Task 5) accepts.
// Unknown $ tokens are validation errors.
var macroTokenRe = regexp.MustCompile(`\$\{[a-zA-Z_][a-zA-Z0-9_]*\}|\$__(?:from|to)(?::[A-Za-z0-9' -]+)?|\$__interval`)

// validateMacros rejects any $ token that is not ${name},
// $__from[:fmt], $__to[:fmt], or $__interval.
func validateMacros(tmpl string) error {
	i := 0
	for {
		pos := strings.IndexByte(tmpl[i:], '$')
		if pos < 0 {
			return nil
		}
		pos += i
		m := macroTokenRe.FindStringIndex(tmpl[pos:])
		if m == nil || m[0] != 0 {
			return fmt.Errorf("unknown macro %q in template %q", firstToken(tmpl[pos:]), tmpl)
		}
		i = pos + m[1]
	}
}

func firstToken(s string) string {
	end := len(s)
	for j, r := range s {
		if r == ' ' || r == '\n' || r == '\t' {
			end = j
			break
		}
	}
	if end > 32 {
		end = 32
	}
	return s[:end]
}

// ToMetadata maps a spec to the connector's public metadata, applying the
// defaults 60s cache TTL, 2 req/s rate limit, 10s timeout for zero values.
func (s *Spec) ToMetadata() connectors.ConnectorMetadata {
	ttl := s.Defaults.CacheTTLSeconds
	if ttl <= 0 {
		ttl = 60
	}
	rl := float64(s.Defaults.RateLimit)
	if rl <= 0 {
		rl = 2
	}
	timeout := s.Defaults.TimeoutSeconds
	if timeout <= 0 {
		timeout = 10
	}
	return connectors.ConnectorMetadata{
		ID:              s.ID,
		Name:            s.Name,
		Description:     s.Description,
		DocsURL:         s.DocsURL,
		Unit:            s.Metadata.Unit,
		Semantics:       connectors.MeasurementSemantics(s.Metadata.Semantics),
		Frequency:       s.Metadata.Frequency,
		CuriosityPrompt: s.Curiosity,
		CacheTTL:        time.Duration(ttl) * time.Second,
		RateLimit:       rl,
		Timeout:         time.Duration(timeout) * time.Second,
	}
}

// ParseTimestamp parses a value into a time. Format "date-iso" is RFC3339,
// "date" YYYY-MM-DD (UTC midnight), "yyyyMMddHH" the compact 2026010215
// (e.g. Wikimedia pageviews), "epoch" a seconds float, "epoch-ms" a
// milliseconds float. With no format it tries date-iso, then a number
// (epoch-ms when |n| >= 1e11, else epoch seconds), then date.
func ParseTimestamp(v interface{}, format string) (time.Time, error) {
	if format == "" {
		if t, err := ParseTimestamp(v, "date-iso"); err == nil {
			return t, nil
		}
		if f, err := toFloat(v); err == nil {
			// 1e11 as seconds is past the year 5000; as milliseconds it is 1973.
			if math.Abs(f) >= 1e11 {
				return ParseTimestamp(v, "epoch-ms")
			}
			return ParseTimestamp(v, "epoch")
		}
		return ParseTimestamp(v, "date")
	}
	switch format {
	case "date-iso":
		s, ok := v.(string)
		if !ok {
			return time.Time{}, fmt.Errorf("timestamp format date-iso needs a string, got %T", v)
		}
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse %q as RFC3339: %v", s, err)
		}
		return t.UTC(), nil
	case "date":
		s, ok := v.(string)
		if !ok {
			return time.Time{}, fmt.Errorf("timestamp format date needs a string, got %T", v)
		}
		t, err := time.Parse("2006-01-02", s)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse %q as YYYY-MM-DD: %v", s, err)
		}
		return t.UTC(), nil
	case "epoch":
		f, err := toFloat(v)
		if err != nil {
			return time.Time{}, err
		}
		sec := int64(f)
		rem := int64((f - float64(sec)) * float64(time.Second))
		return time.Unix(sec, rem).UTC(), nil
	case "epoch-ms":
		f, err := toFloat(v)
		if err != nil {
			return time.Time{}, err
		}
		ms := int64(f)
		return time.Unix(ms/1000, (ms%1000)*int64(time.Millisecond)).UTC(), nil
	case "yyyyMMddHH":
		s, ok := v.(string)
		if !ok {
			return time.Time{}, fmt.Errorf("timestamp format yyyyMMddHH needs a string, got %T", v)
		}
		t, err := time.Parse("2006010215", s)
		if err != nil {
			return time.Time{}, fmt.Errorf("parse %q as yyyyMMddHH: %v", s, err)
		}
		return t.UTC(), nil
	default:
		return time.Time{}, fmt.Errorf("unknown timestamp format %q", format)
	}
}

func toFloat(v interface{}) (float64, error) {
	switch n := v.(type) {
	case float64:
		return n, nil
	case float32:
		return float64(n), nil
	case int:
		return float64(n), nil
	case int64:
		return float64(n), nil
	case string:
		f, err := strconv.ParseFloat(n, 64)
		if err != nil {
			return 0, fmt.Errorf("timestamp %q is not a number", n)
		}
		return f, nil
	}
	return 0, fmt.Errorf("timestamp %v is neither a number nor a string", v)
}
