package connectors

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Loader handles loading declarative connector definitions from files.
type Loader struct {
	baseDir string
}

// NewLoader creates a new Loader with a base directory for YAML files.
func NewLoader(baseDir string) *Loader {
	return &Loader{baseDir: baseDir}
}

// LoadAll loads all YAML files from the base directory and returns their definitions.
func (l *Loader) LoadAll() ([]ConnectorDefinition, error) {
	var defs []ConnectorDefinition

	files, err := filepath.Glob(filepath.Join(l.baseDir, "*.yml"))
	if err != nil {
		return nil, fmt.Errorf("failed to glob connector files: %w", err)
	}

	for _, file := range files {
		def, err := l.LoadFile(file)
		if err != nil {
			return nil, fmt.Errorf("failed to load file %s: %w", file, err)
		}
		defs = append(defs, *def)
	}

	return defs, nil
}

// LoadFile loads a single YAML connector definition from a file.
func (l *Loader) LoadFile(path string) (*ConnectorDefinition, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var def ConnectorDefinition
	if err := yaml.Unmarshal(data, &def); err != nil {
		return nil, fmt.Errorf("failed to unmarshal YAML: %w", err)
	}

	return &def, nil
}

// ToExtractor converts a ConnectorResponse into an Extractor for data extraction.
func (cr *ConnectorResponse) ToExtractor() Extractor {
	extractor := Extractor{
		ListPath:      cr.ListPath,
		TimestampPath: cr.Timestamp,
		ValuePath:     cr.Value,
		LabelPaths:    make(map[string]string),
	}

	if cr.Labels != "" {
		// Parse labels. Expected format: "key1:path1,key2:path2"
		separator := cr.LabelSeparator
		if separator == "" {
			separator = ","
		}
		pairs := strings.Split(cr.Labels, separator)
		for _, pair := range pairs {
			parts := strings.SplitN(pair, ":", 2)
			if len(parts) == 2 {
				extractor.LabelPaths[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
			}
		}
	}

	return extractor
}