package declarative

import (
	"fmt"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/openobservatory/openobservatory/pkg/connectors"
)

// Expand substitutes ${name} from params and macros $__from[:fmt], $__to[:fmt],
// and $__interval. Default time format RFC3339; fmt supports yyyy-MM-dd, yyyy-MM-dd'T'HH:mm:ss,
// yyyy-MM-dd HH:mm:ss, epoch, epoch-ms, yyyyMMddHH. Unknown $tokens are a validation error.
func Expand(tmpl string, params map[string]string, tr data.TimeRange, interval connectors.Interval) (string, error) {
	var err error
	result := macroTokenRe.ReplaceAllStringFunc(tmpl, func(match string) string {
		if err != nil {
			return ""
		}

		// 1. Handle ${name}
		if strings.HasPrefix(match, "${") {
			name := match[2 : len(match)-1]
			if val, ok := params[name]; ok {
				return val
			}
			err = fmt.Errorf("parameter %q not found", name)
			return ""
		}

		// 2. Handle $__from[:fmt], $__to[:fmt], $__interval
		if strings.HasPrefix(match, "$__") {
			var t time.Time
			var format string

			if match == "$__interval" {
				t = time.Unix(int64(interval.Duration.Seconds()), 0)
				format = ""
			} else if strings.HasPrefix(match, "$__from") {
				t = tr.From
				if idx := strings.Index(match, ":"); idx != -1 {
					format = match[idx+1:]
				}
			} else if strings.HasPrefix(match, "$__to") {
				t = tr.To
				if idx := strings.Index(match, ":"); idx != -1 {
					format = match[idx+1:]
				}
			} else {
				err = fmt.Errorf("unknown macro: %s", match)
				return ""
			}

			res, fmtErr := formatTime(t, format)
			if fmtErr != nil {
				err = fmtErr
				return ""
			}
			return res
		}

		err = fmt.Errorf("unknown token: %s", match)
		return ""
	})

	if err != nil {
		return "", err
	}
	return result, nil
}

func formatTime(t time.Time, format string) (string, error) {
	t = t.UTC()
	switch format {
	case "":
		return t.Format(time.RFC3339), nil
	case "yyyy-MM-dd":
		return t.Format("2006-01-02"), nil
	case "yyyy-MM-dd'T'HH:mm:ss":
		return t.Format("2006-01-02T15:04:05"), nil
	case "yyyy-MM-dd HH:mm:ss":
		return t.Format("2006-01-02 15:04:05"), nil
	case "epoch":
		return fmt.Sprintf("%d", t.Unix()), nil
	case "epoch-ms":
		return fmt.Sprintf("%d", t.UnixMilli()), nil
	case "yyyyMMddHH":
		return t.Format("2006010215"), nil
	default:
		return "", fmt.Errorf("unknown time format: %s", format)
	}
}
