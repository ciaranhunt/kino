package app

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var embyTokenField = regexp.MustCompile(`(?i)(?:^|,)\s*Token\s*=\s*"([^"]*)"`)

// EmbyAccessToken extracts an Emby-compatible token from request headers or
// the api_key query parameter.
func EmbyAccessToken(r *http.Request) string {
	if value := r.Header.Get("X-Emby-Token"); value != "" {
		return value
	}
	for _, name := range []string{"X-Emby-Authorization", "Authorization"} {
		scheme, value, _ := strings.Cut(r.Header.Get(name), " ")
		if strings.EqualFold(scheme, "Emby") || strings.EqualFold(scheme, "MediaBrowser") {
			if match := embyTokenField.FindStringSubmatch(value); match != nil {
				return match[1]
			}
		}
	}
	return parameterValue(r.URL.Query(), "api_key")
}

func parameterValue(query url.Values, key string) string {
	if query.Has(key) {
		return query.Get(key)
	}
	for name, values := range query {
		if strings.EqualFold(name, key) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}
