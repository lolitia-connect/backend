package proxygroup

import (
	"fmt"
	"slices"
)

func Clash(name, kind, builtin string, options map[string]any, targets []string) map[string]any {
	kind = CanonicalType(kind)
	if builtin == "auto" {
		kind = "url-test"
	}
	if len(targets) == 0 {
		targets = []string{"DIRECT"}
	}
	out := map[string]any{"name": name, "type": kind, "proxies": targets}
	if hidden, ok := options["hidden"].(bool); ok {
		out["hidden"] = hidden
	} else if builtin == "auto" {
		out["hidden"] = true
	}
	if kind == "select" {
		if selected, ok := options["default"].(string); ok {
			if index := slices.Index(targets, selected); index > 0 {
				out["proxies"] = slices.Concat([]string{selected}, targets[:index], targets[index+1:])
			}
		}
		return out
	}
	if kind == "url-test" || kind == "fallback" || kind == "load-balance" {
		copyOptions(out, options, "url", "interval", "timeout", "lazy")
		if kind == "url-test" {
			copyOptions(out, options, "tolerance")
		}
		if kind == "load-balance" {
			copyOptions(out, options, "strategy")
		}
	}
	return out
}

func SingBox(name, kind, builtin string, options map[string]any, targets []string) map[string]any {
	if builtin == "direct" {
		return map[string]any{"tag": name, "type": "direct"}
	}
	out := map[string]any{"tag": name, "type": "selector", "outbounds": targets}
	if CanonicalType(kind) == "url-test" || builtin == "auto" {
		out["type"] = "urltest"
		copyOptions(out, options, "url", "tolerance", "interrupt_exist_connections")
		for _, key := range []string{"interval", "idle_timeout"} {
			if seconds, ok := options[key]; ok {
				if number, ok := seconds.(float64); ok {
					out[key] = fmt.Sprintf("%.0fs", number)
				} else {
					out[key] = fmt.Sprintf("%vs", seconds)
				}
			}
		}
	} else if CanonicalType(kind) == "select" {
		if selected, ok := options["default"].(string); ok && slices.Contains(targets, selected) {
			out["default"] = selected
		}
		copyOptions(out, options, "interrupt_exist_connections")
	}
	return out
}

func copyOptions(dst, src map[string]any, keys ...string) {
	for _, key := range keys {
		if value, ok := src[key]; ok {
			dst[key] = value
		}
	}
}
