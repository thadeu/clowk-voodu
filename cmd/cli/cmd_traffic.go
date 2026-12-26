// cmd_traffic.go is `vd traffic` and `vd waf`: the switches of the box
// itself. The console owns the settings and the rules. These verbs are for
// when it is not there, or when a rule closed a site.
//
//	vd traffic status
//	vd traffic enable | disable
//	vd waf status
//	vd waf off | on

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type trafficStatus struct {
	Settings struct {
		Version     int64  `json:"version"`
		Enabled     bool   `json:"enabled"`
		IPMode      string `json:"ip_mode"`
		IPHours     int    `json:"ip_hours"`
		RequestDays int    `json:"request_days"`
	} `json:"settings"`

	Health struct {
		LastRequestAt *time.Time `json:"last_request_at,omitempty"`
		Paused        string     `json:"paused,omitempty"`
		Error         string     `json:"error,omitempty"`
	} `json:"health"`

	DiskBytes int64  `json:"disk_bytes"`
	CountryDB string `json:"country_db,omitempty"`

	WAF wafStatus `json:"waf"`

	Router struct {
		InactiveRules []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"inactive_rules,omitempty"`
		Degraded string `json:"degraded,omitempty"`
	} `json:"router"`

	RouterError string `json:"router_error,omitempty"`
}

type wafStatus struct {
	Version   int64  `json:"version"`
	Mode      string `json:"mode"`
	Rules     int    `json:"rules"`
	TurnedOff bool   `json:"turned_off"`
}

func newTrafficCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "traffic",
		Short: "Collect the requests that reach this host",
		Long: `traffic records who visits the sites of this host, for Traffic Analytics on
the console: site, path, status, country, browser and, for a few hours, the
address of the visitor.

The console sets how long each thing is kept. Here you turn it on and off.`,
	}

	cmd.AddCommand(
		newTrafficStatusCmd("Show what this host collects", renderTrafficStatus),
		newTrafficSwitchCmd("enable", "Start to collect requests", "collecting requests"),
		newTrafficSwitchCmd("disable", "Stop to collect requests", "stopped collecting requests; what is stored still expires on time"),
	)

	return cmd
}

func newWAFCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "waf",
		Short: "Turn the firewall of this host off and on",
		Long: `waf is the switch of the firewall on the host itself. Rules are written on
the console.

If a rule closed a site, or closed the console:

  vd waf off

It stays off, also when the console sends new rules, until ` + "`vd waf on`" + `
or "Turn on" on the console.`,
	}

	cmd.AddCommand(
		newTrafficStatusCmd("Show the firewall of this host", renderWAFStatus),
		newWAFSwitchCmd("on", "Apply the rules of the console again"),
		newWAFSwitchCmd("off", "Stop applying every rule"),
	)

	return cmd
}

// newTrafficStatusCmd is the `status` verb of both commands. They show two
// parts of one answer.
func newTrafficStatusCmd(short string, render func(io.Writer, trafficStatus, time.Time)) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var status trafficStatus

			if err := wireCall(cmd, http.MethodGet, "/traffic", nil, &status); err != nil {
				return err
			}

			if outputIsJSON(cmd) {
				return json.NewEncoder(os.Stdout).Encode(status)
			}

			render(os.Stdout, status, time.Now())

			return nil
		},
	}
}

func newTrafficSwitchCmd(verb, short, done string) *cobra.Command {
	return &cobra.Command{
		Use:   verb,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := wireCall(cmd, http.MethodPost, "/traffic/"+verb, nil, nil); err != nil {
				return err
			}

			fmt.Fprintf(os.Stdout, "%s %s\n", check(), done)

			return nil
		},
	}
}

func newWAFSwitchCmd(verb, short string) *cobra.Command {
	return &cobra.Command{
		Use:   verb,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var status wafStatus

			if err := wireCall(cmd, http.MethodPost, "/traffic/waf/"+verb, nil, &status); err != nil {
				return err
			}

			fmt.Fprintf(os.Stdout, "%s %s\n", check(), wafLine(status))

			return nil
		},
	}
}

func renderTrafficStatus(out io.Writer, status trafficStatus, now time.Time) {
	settings, health := status.Settings, status.Health

	if !settings.Enabled {
		fmt.Fprintln(out, "collection: off. Turn it on with `vd traffic enable`, or on the console.")

		return
	}

	fmt.Fprintf(out, "collection:  on, %s\n", lastRequest(health.LastRequestAt, now))
	fmt.Fprintf(out, "requests:    kept for %d days, %s on disk\n", settings.RequestDays, humanBytes(status.DiskBytes))
	fmt.Fprintf(out, "addresses:   %s\n", addressLine(settings.IPMode, settings.IPHours))
	fmt.Fprintf(out, "countries:   %s\n", orElse(status.CountryDB, "no database yet"))

	if health.Paused != "" {
		fmt.Fprintf(out, "%s paused: %s\n", warn(), health.Paused)
	}

	if health.Error != "" {
		fmt.Fprintf(out, "%s %s\n", warn(), health.Error)
	}

	renderRouterProblems(out, status)
}

func renderWAFStatus(out io.Writer, status trafficStatus, _ time.Time) {
	fmt.Fprintf(out, "waf: %s\n", wafLine(status.WAF))

	for _, rule := range status.Router.InactiveRules {
		fmt.Fprintf(out, "%s rule %s is inactive: %s\n", warn(), rule.ID, rule.Reason)
	}

	renderRouterProblems(out, status)
}

func renderRouterProblems(out io.Writer, status trafficStatus) {
	for _, problem := range []string{status.Router.Degraded, status.RouterError} {
		if problem != "" {
			fmt.Fprintf(out, "%s %s\n", warn(), problem)
		}
	}
}

func wafLine(status wafStatus) string {
	rules := fmt.Sprintf("%d rules", status.Rules)

	if status.Rules == 1 {
		rules = "1 rule"
	}

	switch {
	case status.TurnedOff:
		return "off on this host, " + rules + " waiting for `vd waf on`"
	case status.Version == 0:
		return "no rules yet, write them on the console"
	case status.Mode == "record":
		return "recording only, " + rules
	case status.Mode == "block":
		return "blocking, " + rules
	default:
		return "off on the console, " + rules
	}
}

func addressLine(mode string, hours int) string {
	switch mode {
	case "off":
		return "not stored"
	case "short":
		return fmt.Sprintf("shortened, kept for %d hours", hours)
	default:
		return fmt.Sprintf("kept for %d hours", hours)
	}
}

func lastRequest(at *time.Time, now time.Time) string {
	if at == nil {
		return "no request since the controller started"
	}

	return "last request " + humanAgo(now.Sub(*at)) + " ago"
}

func orElse(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}

	return value
}
