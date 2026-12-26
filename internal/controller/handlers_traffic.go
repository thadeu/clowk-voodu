// handlers_traffic.go serves the traffic plane: the requests for the
// console's warehouse, the settings, and the firewall. The PAT plane needs
// the `traffic` scope for all of it. `vd traffic` and `vd waf` use the same
// handlers without a token, on the box.

package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"

	"go.voodu.clowk.in/internal/activity"
)

// withTraffic answers 503 on a controller without the traffic plane.
func (a *API) withTraffic(next func(t *Traffic, w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.Traffic == nil {
			writeErr(w, http.StatusServiceUnavailable, errors.New("traffic: not available on this controller"))

			return
		}

		next(a.Traffic, w, r)
	}
}

// patWholeHost refuses a PAT limited to some resource scopes. The requests
// and the firewall belong to every site of the host.
func patWholeHost(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if pat := PATFromContext(r.Context()); pat != nil && len(pat.ResourceScopes) > 0 {
			writeErr(w, http.StatusForbidden, errors.New("this token is limited to some resource scopes, and traffic is of the whole host"))

			return
		}

		next(w, r)
	}
}

// handleTrafficStatus answers GET /traffic.
func (a *API) handleTrafficStatus(t *Traffic, w http.ResponseWriter, r *http.Request) {
	status, err := t.Status(r.Context())

	writeTraffic(w, status, err)
}

// handleTrafficDump streams the requests newer than `since`, in the contract
// of /metrics/dump.
//
//	GET /traffic/dump?since=<unix_ts>
func (a *API) handleTrafficDump(t *Traffic, w http.ResponseWriter, r *http.Request) {
	since, err := parseSince(r.URL.Query().Get("since"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)

		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	// The status is already sent. A stream cut short is asked again with
	// the same since.
	_ = t.Collector.Store().Dump(w, since)
}

// handleTrafficSettings answers PUT /traffic/settings.
func (a *API) handleTrafficSettings(t *Traffic, w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)

		return
	}

	w, act := a.beginActivity(w, r, false, activity.Record{Action: activity.ActionTrafficSettings})
	defer act.Finish()

	settings, err := t.PutSettings(r.Context(), body)

	writeTraffic(w, settings, err)
}

// handleTrafficCollect answers POST /traffic/enable and /traffic/disable.
func (a *API) handleTrafficCollect(on bool) http.HandlerFunc {
	return a.withTraffic(func(t *Traffic, w http.ResponseWriter, r *http.Request) {
		w, act := a.beginActivity(w, r, false, activity.Record{Action: activity.ActionTrafficSettings})
		defer act.Finish()

		writeTraffic(w, map[string]bool{"enabled": on}, t.Collect(r.Context(), on))
	})
}

// handleTrafficForget answers POST /traffic/forget with {"ip": "..."}.
//
// In the body and not in the path: paths are logged, here and by whatever
// proxy is in front.
func (a *API) handleTrafficForget(t *Traffic, w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)

		return
	}

	var ask struct {
		IP string `json:"ip"`
	}

	_ = json.Unmarshal(body, &ask)

	address, err := netip.ParseAddr(ask.IP)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("ip: not an IP address"))

		return
	}

	w, act := a.beginActivity(w, r, false, activity.Record{Action: activity.ActionTrafficForget})
	defer act.Finish()

	changed, err := t.Collector.Forget(address.Unmap().String())

	writeTraffic(w, map[string]int{"requests": changed}, err)
}

// handleTrafficClear answers DELETE /traffic/requests.
func (a *API) handleTrafficClear(t *Traffic, w http.ResponseWriter, r *http.Request) {
	w, act := a.beginActivity(w, r, false, activity.Record{Action: activity.ActionTrafficClear})
	defer act.Finish()

	writeTraffic(w, nil, t.Collector.Clear())
}

// handleWAFPut answers PUT /traffic/waf. `?turn_on=true` undoes
// `vd waf off`.
func (a *API) handleWAFPut(t *Traffic, w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)

		return
	}

	w, act := a.beginActivity(w, r, false, activity.Record{Action: activity.ActionWAFUpdate})
	defer act.Finish()

	status, err := t.PutWAF(r.Context(), body, r.URL.Query().Get("turn_on") == "true")

	writeTraffic(w, status, err)
}

// handleWAFSwitch answers POST /traffic/waf/on and /traffic/waf/off.
func (a *API) handleWAFSwitch(on bool) http.HandlerFunc {
	action := activity.ActionWAFOff

	if on {
		action = activity.ActionWAFOn
	}

	return a.withTraffic(func(t *Traffic, w http.ResponseWriter, r *http.Request) {
		w, act := a.beginActivity(w, r, false, activity.Record{Action: action})
		defer act.Finish()

		status, err := t.SwitchWAF(r.Context(), on)

		writeTraffic(w, status, err)
	})
}

// writeTraffic answers with data, or with the status that tells the console
// what to do: 409 has a newer version, 422 needs a change by a person, and
// 502 can be tried again.
func writeTraffic(w http.ResponseWriter, data any, err error) {
	if err == nil {
		writeJSON(w, http.StatusOK, envelope{Status: "ok", Data: data})

		return
	}

	code := http.StatusInternalServerError

	switch {
	case errors.Is(err, ErrTrafficStale):
		code = http.StatusConflict
	case errors.Is(err, ErrTrafficInvalid):
		code = http.StatusUnprocessableEntity
	case errors.Is(err, ErrTrafficRouter):
		code = http.StatusBadGateway
	}

	writeErr(w, code, fmt.Errorf("traffic: %w", err))
}
