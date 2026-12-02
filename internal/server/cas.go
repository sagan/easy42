package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"easy42/internal/engine"
)

// decodeJSONWithCAS reads the request body, unmarshals it into dst, and extracts
// any Compare-And-Swap timestamp ("updated_at" or "modified_at") if present.
// Returns nil *time.Time when neither field is present in the JSON payload.
func decodeJSONWithCAS(r *http.Request, dst any) (*time.Time, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return nil, err
	}
	return parseExpectedTimestamp(body)
}

func parseExpectedTimestamp(body []byte) (*time.Time, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, nil
	}
	val, ok := raw["updated_at"]
	if !ok {
		val, ok = raw["modified_at"]
		if !ok {
			return nil, nil
		}
	}
	trimmed := strings.TrimSpace(string(val))
	if trimmed == "" || trimmed == "null" || trimmed == `""` {
		return nil, nil
	}
	var str string
	if err := json.Unmarshal(val, &str); err != nil {
		return nil, errors.New("invalid updated_at timestamp format")
	}
	str = strings.TrimSpace(str)
	if str == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, str)
	if err != nil {
		t, err = time.Parse(time.RFC3339, str)
		if err != nil {
			return nil, errors.New("invalid updated_at timestamp format")
		}
	}
	if t.IsZero() {
		return nil, nil
	}
	return &t, nil
}

func writeConflictIfMatch(w http.ResponseWriter, err error) bool {
	if errors.Is(err, engine.ErrConflict) {
		writeError(w, http.StatusConflict, err.Error())
		return true
	}
	return false
}
