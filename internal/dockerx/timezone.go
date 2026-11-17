package dockerx

import (
	"strings"
)

// DefaultTimezone is applied to containers when TZ is unset.
const DefaultTimezone = "Asia/Shanghai"

// EnsureTimezone appends TZ=Asia/Shanghai when the env list has no TZ.
func EnsureTimezone(env []string) []string {
	for _, item := range env {
		if strings.HasPrefix(item, "TZ=") {
			return env
		}
	}
	return append(append([]string{}, env...), "TZ="+DefaultTimezone)
}
