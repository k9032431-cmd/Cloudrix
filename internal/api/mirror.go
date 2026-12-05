package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/k9032431-cmd/cloudrix/internal/store"
)

// SetMirror saves the subscription mirror's address in the subscription
// settings, keeping every other setting, and returns the mirror's secret
// (kept if one exists, else new). An empty url turns the mirror off. The
// installer calls it (`cloudrix mirror URL`); the panel reads it on start.
func SetMirror(ctx context.Context, st *store.Store, url string) (string, error) {
	url = strings.TrimRight(strings.TrimSpace(url), "/")
	if url != "" && !strings.HasPrefix(url, "https://") {
		return "", fmt.Errorf("mirror URL must start with https://")
	}
	settings := map[string]any{}
	raw, err := st.GetSetting(ctx, brandingKey)
	switch {
	case err == nil:
		if err := json.Unmarshal([]byte(raw), &settings); err != nil {
			return "", err
		}
	case !errors.Is(err, store.ErrNotFound):
		return "", err
	}
	secret, _ := settings["mirror_secret"].(string)
	if url == "" {
		delete(settings, "mirror_url")
		delete(settings, "mirror_secret")
		secret = ""
	} else {
		if len(secret) < 16 {
			secret = randomHex(24)
		}
		settings["mirror_url"], settings["mirror_secret"] = url, secret
	}
	out, _ := json.Marshal(settings)
	return secret, st.SetSetting(ctx, brandingKey, string(out))
}
