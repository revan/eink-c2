package byos

import (
	"cmp"
	"html/template"
	"net/http"
	"slices"
	"time"

	"github.com/revan/eink-c2/internal/status"
)

type pageDevice struct {
	status.Device
	Name     string
	PageName string
	Key      string
	Seen     bool
}

type pageKey struct {
	Key         string
	PageName    string
	Schedule    string
	Filename    string
	Bytes       int
	OneBit      bool
	LastSuccess time.Time
	NextAttempt time.Time
	Failures    int
	LastErr     string
	Stale       bool
}

type pageData struct {
	Now        time.Time
	Uptime     time.Duration
	Devices    []pageDevice
	Keys       []pageKey
	ServerLogs []status.LogEntry
}

func (s *Server) statusPage(w http.ResponseWriter, _ *http.Request) {
	now := time.Now().In(s.cfg.Location)
	data := pageData{Now: now, Uptime: now.Sub(s.start).Round(time.Second)}

	seen := map[string]status.Device{}
	for _, d := range s.status.Devices() {
		seen[d.MAC] = d
	}
	for mac, d := range s.cfg.Devices {
		pd := pageDevice{Name: d.Name, PageName: d.PageName, Key: d.Key}
		pd.Device, pd.Seen = seen[mac]
		pd.MAC = mac
		pd.Configured = true
		data.Devices = append(data.Devices, pd)
		delete(seen, mac)
	}
	for _, d := range seen {
		data.Devices = append(data.Devices, pageDevice{Device: d, Seen: true})
	}
	slices.SortFunc(data.Devices, func(a, b pageDevice) int { return cmp.Compare(a.MAC, b.MAC) })
	for i := range data.Devices {
		s.prepareLogs(data.Devices[i].Logs)
	}

	for key, st := range s.sched.States() {
		k := pageKey{
			Key: key, PageName: st.PageName, Schedule: st.Schedule.String(),
			LastSuccess: st.LastSuccess, NextAttempt: st.NextAttempt,
			Failures: st.Failures, Stale: st.Stale(now),
		}
		if st.Image != nil {
			k.Filename, k.Bytes, k.OneBit = st.Image.Filename, len(st.Image.PNG), st.Image.OneBit
		}
		if st.LastErr != nil {
			k.LastErr = st.LastErr.Error()
		}
		data.Keys = append(data.Keys, k)
	}
	slices.SortFunc(data.Keys, func(a, b pageKey) int { return cmp.Compare(a.Key, b.Key) })

	data.ServerLogs = s.status.ServerLogs()
	s.prepareLogs(data.ServerLogs)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := statusTmpl.Execute(w, data); err != nil {
		s.log.Error("status page", "err", err)
	}
}

// prepareLogs puts entries newest first, with times in the configured zone;
// they are recorded in the process's. It modifies logs, which must be a copy.
func (s *Server) prepareLogs(logs []status.LogEntry) {
	slices.Reverse(logs)
	for i := range logs {
		logs[i].Time = logs[i].Time.In(s.cfg.Location)
	}
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Format("Jan 2 15:04:05")
}

var statusTmpl = template.Must(template.New("status").Funcs(template.FuncMap{
	"time": fmtTime,
	"ago": func(now, t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return "(" + now.Sub(t).Round(time.Second).String() + " ago)"
	},
	"in": func(now, t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return "(in " + t.Sub(now).Round(time.Second).String() + ")"
	},
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>eink-c2 status</title>
<style>
body { font: 14px/1.4 system-ui, sans-serif; margin: 1.5rem; color: #222; max-width: 1100px; }
h1 { font-size: 1.3rem; margin: 0 0 .25rem; }
h2 { font-size: 1.05rem; margin: 2rem 0 .5rem; border-bottom: 1px solid #ccc; }
table { border-collapse: collapse; width: 100%; }
th, td { text-align: left; padding: .25rem .6rem .25rem 0; vertical-align: top; }
th { font-weight: 600; color: #555; }
code, .mono { font-family: ui-monospace, monospace; font-size: 12px; }
.muted { color: #777; }
.bad { color: #b00020; font-weight: 600; }
.device { display: flex; gap: 1rem; margin-bottom: 1.5rem; flex-wrap: wrap; }
.device img { width: 400px; height: 240px; border: 1px solid #999; image-rendering: pixelated; }
details { margin-top: .5rem; }
</style>
</head>
<body>
<h1>eink-c2</h1>
<div class="muted">{{time .Now}} · up {{.Uptime}}</div>

<h2>Devices</h2>
{{range .Devices}}
<div class="device">
  <a href="/preview/{{.MAC}}"><img src="/preview/{{.MAC}}" alt="current screen for {{.MAC}}"></a>
  <div>
    <div><strong>{{if .Name}}{{.Name}} · {{end}}<span class="mono">{{.MAC}}</span></strong></div>
    {{if .Configured}}<div>Page: {{.PageName}}</div>{{else}}<div class="bad">Not in config</div>{{end}}
    {{if .Seen}}
    <div>Last seen: {{time .LastSeen}} <span class="muted">{{ago $.Now .LastSeen}}</span></div>
    <div>Battery: {{if .Battery}}{{printf "%.2f" .Battery}} V{{else}}unknown{{end}}{{if .LowBattery}} <span class="bad">low</span>{{end}} · RSSI: {{.RSSI}} dBm</div>
    <div>Firmware: {{.Firmware}} {{.Model}}</div>
    <div>Sent: <span class="mono">{{.Filename}}</span>, refresh in {{.RefreshRate}}s</div>
    {{else}}<div class="muted">Not seen since startup</div>{{end}}
    {{if .Logs}}
    <details><summary>{{len .Logs}} device log entries</summary>
    <table>{{range .Logs}}<tr><td class="muted">{{time .Time}}</td><td>{{.Message}}<br><code>{{.Detail}}</code></td></tr>{{end}}</table>
    </details>
    {{end}}
  </div>
</div>
{{else}}<p class="muted">No devices configured or seen.</p>{{end}}

<h2>Pages</h2>
<table>
<tr><th>Page</th><th>Schedule</th><th>Image</th><th>Last success</th><th>Next attempt</th><th>Status</th></tr>
{{range .Keys}}
<tr>
  <td>{{.PageName}}</td>
  <td class="mono">{{.Schedule}}</td>
  <td class="mono">{{if .Filename}}<a href="/images/{{.Filename}}.png">{{.Filename}}</a> {{.Bytes}} B{{if .OneBit}} (1-bit){{end}}{{else}}none{{end}}</td>
  <td>{{time .LastSuccess}}</td>
  <td>{{time .NextAttempt}} <span class="muted">{{in $.Now .NextAttempt}}</span></td>
  <td>{{if .LastErr}}<span class="bad">{{.Failures}} failures</span>: {{.LastErr}}{{else}}ok{{end}}{{if .Stale}} <span class="bad">stale</span>{{end}}</td>
</tr>
{{end}}
</table>

<h2>Server log</h2>
<table>
{{range .ServerLogs}}<tr><td class="muted">{{time .Time}}</td><td>{{.Level}}</td><td>{{.Message}} <code>{{.Detail}}</code></td></tr>
{{else}}<tr><td class="muted">Nothing logged.</td></tr>{{end}}
</table>
</body>
</html>
`))
