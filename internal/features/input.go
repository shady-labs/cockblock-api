// Package features handles the workspace API after a bearer key or dashboard
// session has been resolved to an authorized workspace by the HTTP router.
package features

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/shady-labs/cockblock-api/internal/network"
)

// Error contains only a client-safe validation message.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string  { return e.Message }
func bad(message string) *Error { return &Error{400, message} }

var webhookCap = &Error{409, "This workspace has reached 25 webhooks."}
var missing = &Error{404, "Resource not found."}

// Body preserves the JSON object and size constraints of the deployed API.
func Body(r *http.Request) (map[string]any, *Error) {
	if typ, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); typ != "application/json" {
		return nil, &Error{415, "Send an application/json body."}
	}
	const max = 32768
	if r.ContentLength > max {
		return nil, &Error{413, "Body limit is 32 KiB."}
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if len(raw) > max {
		return nil, &Error{413, "Body limit is 32 KiB."}
	}
	var obj map[string]any
	if err != nil || json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil, bad("The body must be a JSON object.")
	}
	return obj, nil
}

// Text counts UTF-16 code units, matching JavaScript string lengths.
func Text(value any, field string, max int, optional bool) (string, *Error) {
	s, ok := value.(string)
	s = strings.TrimFunc(s, func(c rune) bool {
		return c == '\ufeff' || unicode.IsSpace(c) && c != '\u0085'
	})
	n := 0
	for _, c := range s {
		n += utf16.RuneLen(c)
	}
	if !ok || n > max || !optional && s == "" {
		limits := "between 1 and"
		if optional {
			limits = "of up to"
		}
		return "", bad(fmt.Sprintf("%s must be a string %s %d characters.", field, limits, max))
	}
	return s, nil
}

// Keep only the first validation failure so compound requests surface errors
// in the same order as the original handlers.
type input struct {
	values map[string]any
	err    error
}

func (v *input) check(err error) {
	if v.err == nil {
		v.err = err
	}
}

func (v *input) get(key string, fallback any) any {
	if val := v.values[key]; val != nil {
		return val
	}
	return fallback
}

func (v *input) text(key string, max int, fallback any) string {
	s, problem := Text(v.get(key, fallback), key, max, key == "description")
	if problem != nil {
		v.check(problem)
	}
	return s
}

func (v *input) choice(key string, value any, options ...string) string {
	s, ok := value.(string)
	if !ok || !slices.Contains(options, s) {
		v.check(bad(key + " must be one of " + strings.Join(options, ", ") + "."))
	}
	return s
}

func (v *input) integer(key string, fallback any, min, max int) int {
	// PostgreSQL's pgx simple column projection returns int32 for existing integers.
	value := v.get(key, fallback)
	n := float64(-1)
	switch val := value.(type) {
	case int:
		n = float64(val)
	case int32:
		n = float64(val)
	case float64:
		n = val
	}
	if n < float64(min) || n > float64(max) || float64(int(n)) != n {
		v.check(bad(fmt.Sprintf("%s must be an integer between %d and %d.", key, min, max)))
	}
	return int(n)
}

func (v *input) boolean(key string, fallback any) bool {
	b, ok := v.get(key, fallback).(bool)
	if !ok {
		v.check(bad(key + " must be a boolean."))
	}
	return b
}

func (v *input) endpoint(key string, fallback any) string {
	s := v.text(key, 2048, fallback)
	if v.err != nil {
		return ""
	}
	normalized, err := network.Endpoint(s)
	if err != nil {
		v.check(bad(err.Error()))
	}
	return normalized
}

func uuid() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
