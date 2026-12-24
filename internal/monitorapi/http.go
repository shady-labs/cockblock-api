package monitorapi

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/shady-labs/cockblock-api/internal/apihttp"
)

var (
	workspaceBearer = regexp.MustCompile(`(?i)^Bearer (ovl_[a-zA-Z0-9_-]{43})$`)
	monitorPath     = regexp.MustCompile(`^/v1/monitors/([a-f0-9-]+)(/checks)?$`)
	decimal         = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
)

type Handler struct {
	store  Store
	logger *slog.Logger
	now    func() time.Time
}

func New(store Store, logger *slog.Logger) *Handler {
	return &Handler{store: store, logger: logger, now: time.Now}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.EscapedPath()
	match := monitorPath.FindStringSubmatch(path)
	list := path == "/v1/monitors"
	if r.Method != http.MethodGet || (!list && match == nil) {
		apihttp.JSON(w, http.StatusNotFound, errorBody{"Resource not found."})
		return
	}
	key := workspaceBearer.FindStringSubmatch(r.Header.Get("Authorization"))
	if key == nil {
		unauthorized(w, false)
		return
	}
	h.read(w, r, list, match, func(read func(WorkspaceReader) error) error {
		return h.store.ReadWorkspace(r.Context(), key[1], read)
	}, false)
}

func (h *Handler) read(w http.ResponseWriter, r *http.Request, list bool, match []string, workspace func(func(WorkspaceReader) error) error, dashboard bool) {
	var result any
	err := workspace(func(reader WorkspaceReader) error {
		query := r.URL.RawQuery
		if list {
			limit, err := integer(query, "recentChecks", 0, 1, 30)
			if err != nil {
				return err
			}
			items, err := reader.List(r.Context(), int(limit))
			if items == nil {
				items = []Monitor{}
			}
			result = itemList[Monitor]{Items: items}
			return err
		}

		item, err := reader.Get(r.Context(), match[1])
		if err != nil {
			return err
		}
		if match[2] == "" {
			result = item
			return nil
		}
		limit, err := integer(query, "limit", 50, 1, 200)
		if err != nil {
			return err
		}
		before, err := integer(query, "before", h.now().UnixMilli()+1, 1, 9_007_199_254_740_991)
		if err != nil {
			return err
		}
		items, err := reader.History(r.Context(), item.ID, int(limit), before)
		if items == nil {
			items = []Check{}
		}
		result = itemList[Check]{Items: items}
		return err
	})
	var invalid *invalidInteger
	switch {
	case err == nil:
		apihttp.JSON(w, http.StatusOK, result)
	case errors.Is(err, ErrUnauthorized):
		unauthorized(w, dashboard)
	case errors.Is(err, ErrNotFound):
		apihttp.JSON(w, http.StatusNotFound, errorBody{"Resource not found."})
	case errors.As(err, &invalid):
		apihttp.JSON(w, http.StatusBadRequest, errorBody{invalid.Error()})
	default:
		h.logger.Error("monitor read failed", "path_kind", routeKind(list, match))
		apihttp.JSON(w, http.StatusInternalServerError, errorBody{"Unexpected service error."})
	}
}

func routeKind(list bool, match []string) string {
	if list {
		return "list"
	}
	if len(match) > 2 && match[2] != "" {
		return "history"
	}
	return "detail"
}

type itemList[T any] struct {
	Items []T `json:"items"`
}

type errorBody struct {
	Error string `json:"error"`
}

type invalidInteger struct {
	key      string
	min, max int64
}

func (e *invalidInteger) Error() string {
	return e.key + " must be an integer between " + strconv.FormatInt(e.min, 10) + " and " + strconv.FormatInt(e.max, 10) + "."
}

func integer(query, key string, fallback, min, max int64) (int64, error) {
	for part := range strings.SplitSeq(query, "&") {
		rawName, rawValue, _ := strings.Cut(part, "=")
		name, err := url.QueryUnescape(rawName)
		if err != nil || name != key {
			continue
		}
		decoded, err := url.QueryUnescape(rawValue)
		if err != nil {
			return 0, &invalidInteger{key, min, max}
		}
		value, err := parseNumber(strings.TrimFunc(decoded, func(r rune) bool {
			return unicode.IsSpace(r) || r == '\ufeff'
		}))
		if err != nil || math.Trunc(value) != value || value < float64(min) || value > float64(max) {
			return 0, &invalidInteger{key, min, max}
		}
		return int64(value), nil
	}
	return fallback, nil
}

// The previous handler coerces numeric query values with JavaScript Number.
func parseNumber(value string) (float64, error) {
	if len(value) > 2 && value[0] == '0' {
		base := map[byte]int{'x': 16, 'X': 16, 'b': 2, 'B': 2, 'o': 8, 'O': 8}[value[1]]
		if base != 0 {
			number, err := strconv.ParseUint(value[2:], base, 64)
			return float64(number), err
		}
	}
	if !decimal.MatchString(value) {
		return 0, strconv.ErrSyntax
	}
	return strconv.ParseFloat(value, 64)
}

func unauthorized(w http.ResponseWriter, dashboard bool) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="overline"`)
	message := "A valid workspace API key is required."
	if dashboard {
		message = "Sign in to continue."
	}
	apihttp.JSON(w, http.StatusUnauthorized, errorBody{message})
}

// ServeScopedRead reuses the deployed pagination, cursor and response contract
// for monitor reads from an already authorized workspace.
func ServeScopedRead(w http.ResponseWriter, r *http.Request, scope func(context.Context, func(WorkspaceReader) error) error) {
	path := r.URL.EscapedPath()
	match := monitorPath.FindStringSubmatch(path)
	list := path == "/v1/monitors"
	if r.Method != http.MethodGet || (!list && match == nil) {
		apihttp.JSON(w, http.StatusNotFound, errorBody{"Resource not found."})
		return
	}
	h := &Handler{logger: slog.Default(), now: time.Now}
	h.read(w, r, list, match, func(read func(WorkspaceReader) error) error {
		return scope(r.Context(), read)
	}, false)
}
