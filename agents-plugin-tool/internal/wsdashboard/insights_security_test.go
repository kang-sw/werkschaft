package wsdashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestInsightsMutationsTrustedWrite(t *testing.T) {
	f := startPageFixture(t, lanMode)
	d := f.d
	localHost := "127.0.0.1:" + strconv.Itoa(d.Endpoint().Port)
	lanHost := "192.168.7.20:" + strconv.Itoa(d.Endpoint().Port)
	request := func(method, path, origin string, lan bool) int {
		r := authRequest(method, path, "{}")
		r.Host = localHost
		if lan {
			r.Host = lanHost
			r.RemoteAddr = "192.168.7.30:50000"
			r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: readLANToken(t, f.dir)})
		} else {
			r.AddCookie(authCookie(t, d))
		}
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "text/plain")
		return authServe(d, r).Code
	}
	if d.insightsReports == nil {
		t.Fatal("missing report host")
	}
	for _, tc := range []struct {
		name, origin string
		lan          bool
		want         int
	}{
		{"foreign", "https://foreign.example", false, 403},
		{"lan", "http://" + lanHost, true, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := request("POST", "/api/insights/jobs", tc.origin, tc.lan); got != tc.want {
				t.Fatalf("POST=%d want %d", got, tc.want)
			}
			d.insightsReports.mu.RLock()
			n := len(d.insightsReports.jobs)
			d.insightsReports.mu.RUnlock()
			if n != 0 {
				t.Fatalf("rejected POST created %d jobs", n)
			}
		})
	}
	r := authRequest("POST", "/api/insights/jobs", "{}")
	r.Host = localHost
	r.Header.Set("Origin", "http://"+localHost)
	r.AddCookie(authCookie(t, d))
	w := authServe(d, r)
	if w.Code != 202 {
		t.Fatalf("POST=%d %s", w.Code, w.Body.String())
	}
	var response map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	job := waitReportJob(t, d, response["job_id"])
	if job.Status != "done" {
		t.Fatalf("job=%+v", job)
	}
	path := "/api/insights/reports/" + job.ReportID
	file := filepath.Join(d.insightsReports.dir, job.ReportID+".html")
	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		origin string
		lan    bool
		want   int
	}{
		{"https://foreign.example", false, 403},
		{"http://" + lanHost, true, 404},
	} {
		if got := request("DELETE", path, tc.origin, tc.lan); got != tc.want {
			t.Fatalf("DELETE=%d want %d", got, tc.want)
		}
		raw, err := os.ReadFile(file)
		if err != nil || string(raw) != string(original) {
			t.Fatalf("report changed: %v", err)
		}
		rows := d.insightsReports.list()
		if len(rows) != 1 || rows[0].ID != job.ReportID {
			t.Fatalf("report index changed: %+v", rows)
		}
	}
	if got := request("DELETE", path, "http://"+localHost, false); got != 204 {
		t.Fatalf("DELETE=%d", got)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("report retained: %v", err)
	}
	if len(d.insightsReports.list()) != 0 {
		t.Fatal("report index retained")
	}
}
