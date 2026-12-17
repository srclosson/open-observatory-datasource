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

	"github.com/srclosson/open-observatory-datasource/pkg/connectors"
)

// Spec is a declarative connector definition loaded from YAML.
type Spec struct {
	ID          string          `yaml:"id" json:"id,omitempty"`
	Name        string          `yaml:"name" json:"name,omitempty"`
	Description string          `yaml:"description" json:"description,omitempty"`
	DocsURL     string          `yaml:"docs_url" json:"docsUrl,omitempty"`
	BaseURL     string          `yaml:"base_url" json:"baseUrl,omitempty"`
	Defaults    Defaults        `yaml:"defaults" json:"defaults,omitempty"`
	Request     RequestSpec     `yaml:"request" json:"request,omitempty"`
	Response    ResponseSpec    `yaml:"response" json:"response,omitempty"`
	Metadata    MetadataSpec    `yaml:"metadata" json:"metadata,omitempty"`
	Parameters  []ParameterSpec `yaml:"parameters" json:"parameters,omitempty"`
	Panels      []PanelSpec     `yaml:"panels" json:"panels,omitempty"`
	Curiosity   string          `yaml:"curiosity" json:"curiosity,omitempty"`
}

type Defaults struct {
	CacheTTLSeconds int `yaml:"cache_ttl" json:"cacheTtl,omitempty"`   // default 60
	RateLimit       int `yaml:"rate_limit" json:"rateLimit,omitempty"` // default 2 (req/s)
	TimeoutSeconds  int `yaml:"timeout" json:"timeout,omitempty"`      // default 10
}

type RequestSpec struct {
	Method  string            `yaml:"method" json:"method,omitempty"` // default GET
	Path    string            `yaml:"path" json:"path,omitempty"`
	Params  map[string]string `yaml:"params" json:"params,omitempty"` // template strings
	Headers map[string]string `yaml:"headers" json:"headers,omitempty"`
	Body    string            `yaml:"body" json:"body,omitempty"`
}

type ResponseSpec struct {
	Format    string               `yaml:"format" json:"format,omitempty"` // "json" | "csv" | "geojson"
	List      string               `yaml:"list" json:"list,omitempty"`     // optional list path (e.g. items[*])
	Timestamp FieldSpec            `yaml:"timestamp" json:"timestamp,omitempty"`
	Value     FieldSpec            `yaml:"value" json:"value,omitempty"`
	Labels    map[string]FieldSpec `yaml:"labels" json:"labels,omitempty"` // labelName -> extraction
}

type FieldSpec struct {
	Path   string `yaml:"path" json:"path,omitempty"`
	Format string `yaml:"format" json:"format,omitempty"` // timestamps only: "date-iso"|"date"|"epoch"|"epoch-ms"|"yyyyMMddHH"|"year"
}

type MetadataSpec struct {
	Unit      string `yaml:"unit" json:"unit,omitempty"`
	Semantics string `yaml:"semantics" json:"semantics,omitempty"`
	Frequency string `yaml:"frequency" json:"frequency,omitempty"`
}

type ParameterSpec struct {
	Name        string   `yaml:"name" json:"name,omitempty"`
	Description string   `yaml:"description" json:"description,omitempty"`
	Type        string   `yaml:"type" json:"type,omitempty"`
	Default     string   `yaml:"default" json:"default,omitempty"`
	Options     []string `yaml:"options" json:"options,omitempty"`
}

type PanelSpec struct {
	Panel       string                 `yaml:"panel" json:"panel,omitempty"`
	FieldConfig map[string]interface{} `yaml:"field_config" json:"fieldConfig,omitempty"`
	Reason      string                 `yaml:"reason" json:"reason,omitempty"`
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

// ParseTimestamp parses a value into a time. Format "date-iso" is RFC3339
// (or a zone-less date-time, read as UTC),
// "date" YYYY-MM-DD (UTC midnight), "yyyyMMddHH" the compact 2026010215
// (e.g. Wikimedia pageviews), "epoch" a seconds float, "epoch-ms" a
// milliseconds float; see timeformats.go for year-month, yyyyMMdd, dmy, mdy,
// month-name, quarter and fiscal-year. With no format it tries date-iso, then
// a number (epoch-ms when |n| >= 1e11, else epoch seconds), then date.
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
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02 15:04:05Z07:00"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC(), nil
			}
		}
		return time.Time{}, fmt.Errorf("parse %q as an ISO 8601 date-time", s)
	case "date":
		s, ok := v.(string)
		if !ok {
			return time.Time{}, fmt.Errorf("timestamp format date needs a string, got %T", v)
		}
		t, err := parseDateLoose(strings.TrimSpace(s))
		if err != nil {
			return time.Time{}, err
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
	case "year":
		// A bare year (string or number), e.g. "1850" -> 1850-01-01 UTC.
		var y int
		switch n := v.(type) {
		case float64:
			if n != float64(int(n)) {
				return time.Time{}, fmt.Errorf("year %v is not a whole number", n)
			}
			y = int(n)
		case string:
			s := strings.TrimSpace(n)
			parsed, err := strconv.Atoi(s)
			if err != nil || len(s) != 4 {
				return time.Time{}, fmt.Errorf("parse %q as a four-digit year", n)
			}
			y = parsed
		default:
			return time.Time{}, fmt.Errorf("timestamp format year needs a number or string, got %T", v)
		}
		if y < 1000 || y > 2999 {
			return time.Time{}, fmt.Errorf("year %d out of range", y)
		}
		return time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC), nil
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
	case FormatYearMonth:
		return parseYearMonth(v)
	case FormatYMDCompact:
		return parseYMDCompact(v)
	case FormatDMY:
		return parseDayMonth(v, true)
	case FormatMDY:
		return parseDayMonth(v, false)
	case FormatMonthName:
		return parseMonthName(v)
	case FormatQuarter:
		return parseQuarter(v)
	case FormatFiscalYear:
		return parseFiscalYear(v)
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
		f, ok := ParseNumber(n)
		if !ok {
			return 0, fmt.Errorf("%q is not a number", n)
		}
		return f, nil
	}
	return 0, fmt.Errorf("timestamp %v is neither a number nor a string", v)
}
