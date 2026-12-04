package client

import (
	"encoding/json"
	"net/url"
	"time"
)

type SubscribeApplication struct {
	Id                int64
	Name              string
	Icon              string
	Description       string
	Scheme            string
	UserAgent         string
	IsDefault         bool
	SubscribeTemplate string
	OutputFormat      string
	DefaultParams     string
	RuleSetIds        []int64
	ProxyGroupIds     []int64
	RouteIds          []int64
	DownloadLink      string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// DefaultParamValues parses DefaultParams, stored in query-string form such as
// "mode=rule&emoji=1", into the map templates read. A repeated key keeps its
// first value, matching how the subscription URL's own query string collapses.
func (a *SubscribeApplication) DefaultParamValues() (map[string]string, error) {
	if a == nil || a.DefaultParams == "" {
		return nil, nil
	}
	values, err := url.ParseQuery(a.DefaultParams)
	if err != nil {
		return nil, err
	}
	params := make(map[string]string, len(values))
	for key := range values {
		params[key] = values.Get(key)
	}
	return params, nil
}

type DownloadLink struct {
	IOS     string `json:"ios,omitempty"`
	Android string `json:"android,omitempty"`
	Windows string `json:"windows,omitempty"`
	Mac     string `json:"mac,omitempty"`
	Linux   string `json:"linux,omitempty"`
	Harmony string `json:"harmony,omitempty"`
}

// GetDownloadLink returns the download link for the specified platform.
func (d *DownloadLink) GetDownloadLink(platform string) string {
	if d == nil {
		return ""
	}
	switch platform {
	case "ios":
		return d.IOS
	case "android":
		return d.Android
	case "windows":
		return d.Windows
	case "mac":
		return d.Mac
	case "linux":
		return d.Linux
	case "harmony":
		return d.Harmony
	default:
		return ""
	}
}

// Marshal serializes the DownloadLink to JSON format.
func (d *DownloadLink) Marshal() ([]byte, error) {
	if d == nil {
		var empty DownloadLink
		return json.Marshal(empty)
	}
	return json.Marshal(d)
}

// Unmarshal parses the JSON-encoded data and stores the result in the DownloadLink.
func (d *DownloadLink) Unmarshal(data []byte) error {
	if data == nil || len(data) == 0 {
		*d = DownloadLink{}
		return nil
	}
	return json.Unmarshal(data, d)
}
