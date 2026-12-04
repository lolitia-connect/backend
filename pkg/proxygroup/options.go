package proxygroup

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
)

var ErrOptions = errors.New("invalid proxy group configuration")

func CanonicalType(kind string) string {
	switch kind {
	case "", "selector":
		return "select"
	case "urltest":
		return "url-test"
	default:
		return kind
	}
}

func Supported(kind string) bool {
	return slices.Contains([]string{"select", "url-test", "fallback", "load-balance"}, kind)
}

// CleanOptions drops inactive type-specific fields while preserving custom template metadata.
func CleanOptions(kind string, options map[string]any) error {
	health := kind == "url-test" || kind == "fallback" || kind == "load-balance"
	for key, value := range options {
		active := true
		switch key {
		case "url", "interval", "timeout", "lazy":
			active = health
		case "idle_timeout", "tolerance":
			active = kind == "url-test"
		case "strategy":
			active = kind == "load-balance"
		case "default":
			active = kind == "select"
		case "interrupt_exist_connections":
			active = kind == "select" || kind == "url-test"
		case "hidden":
		default:
			continue
		}
		if !active || value == nil || value == "" {
			delete(options, key)
			continue
		}
		valid := true
		switch key {
		case "url":
			s, _ := value.(string)
			u, err := url.Parse(strings.TrimSpace(s))
			valid = err == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https")
			options[key] = strings.TrimSpace(s)
		case "interval", "timeout", "idle_timeout", "tolerance":
			n, ok := value.(float64)
			valid = ok && n == math.Trunc(n) && n >= 0 && n <= math.MaxInt32 && (key == "tolerance" || n > 0)
			if key == "tolerance" && n > math.MaxUint16 {
				valid = false
			}
		case "strategy":
			s, _ := value.(string)
			valid = slices.Contains([]string{"consistent-hashing", "round-robin", "sticky-sessions"}, s)
		case "default":
			_, valid = value.(string)
		default:
			_, valid = value.(bool)
		}
		if !valid {
			return fmt.Errorf("%w: %s", ErrOptions, key)
		}
	}
	return nil
}
