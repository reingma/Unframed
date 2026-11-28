// Command spike-measure times requests to the ENG-55 CloudFront distribution
// and summarizes the samples against the agreed budgets. Spike only.
//
//	spike-measure sample -url URL -n N -miss -label L -out samples.jsonl
//	spike-measure summarize samples.jsonl
package main

import (
	"bufio"
	"crypto/rand"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"slices"
	"sort"
	"time"
)

type sample struct {
	Label     string    `json:"label"`
	At        time.Time `json:"at"`
	URL       string    `json:"url"`
	RequestID string    `json:"requestId"`
	Status    int       `json:"status"`
	XCache    string    `json:"xCache"`
	CfID      string    `json:"cfId"`
	CfPop     string    `json:"cfPop"`
	TTFBms    float64   `json:"ttfbMs"`
	TotalMs   float64   `json:"totalMs"`
	Reused    bool      `json:"connReused"`
	Bytes     int       `json:"bytes"`
	Error     string    `json:"error,omitempty"`
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: spike-measure sample|summarize ...")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "sample":
		err = runSample(os.Args[2:])
	case "summarize":
		err = runSummarize(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "spike-measure:", err)
		os.Exit(1)
	}
}

func runSample(args []string) error {
	fs := flag.NewFlagSet("sample", flag.ExitOnError)
	url := fs.String("url", "", "page URL")
	warmURL := fs.String("warm-url", "", "cached URL requested first to open the connection")
	n := fs.Int("n", 1, "samples")
	miss := fs.Bool("miss", false, "add a unique query string so CloudFront misses")
	label := fs.String("label", "", "sample label")
	out := fs.String("out", "", "JSONL file to append to")
	fs.Parse(args)
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	client := &http.Client{Timeout: 30 * time.Second}
	if *warmURL != "" {
		if err := warmUp(client, *warmURL); err != nil {
			return fmt.Errorf("warm-up: %w", err)
		}
	}
	for range *n {
		target := *url
		if *miss {
			target += "?spike=" + rand.Text()
		}
		s, err := measure(client, target, *label)
		if err != nil {
			s.Error = err.Error()
		}
		line, _ := json.Marshal(s)
		if _, err := f.Write(append(line, '\n')); err != nil {
			return err
		}
	}
	return nil
}

// warmUp opens the connection, retrying transient failures such as DNS
// lookups so that one does not abort a cold sample.
func warmUp(client *http.Client, target string) error {
	var err error
	for attempt := range 5 {
		if _, err = measure(client, target, "warmup"); err == nil {
			return nil
		}
		time.Sleep(time.Duration(attempt+1) * 2 * time.Second)
	}
	return err
}

func measure(client *http.Client, target, label string) (sample, error) {
	s := sample{Label: label, At: time.Now().UTC(), URL: target, RequestID: rand.Text()}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return s, err
	}
	req.Header.Set("X-Request-ID", s.RequestID)
	req.Header.Set("Accept-Encoding", "gzip, br")
	var start, first time.Time
	trace := &httptrace.ClientTrace{
		GotConn:              func(info httptrace.GotConnInfo) { s.Reused = info.Reused },
		GotFirstResponseByte: func() { first = time.Now() },
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	start = time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return s, err
	}
	n, err := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	s.TotalMs = msSince(start, time.Now())
	s.TTFBms = msSince(start, first)
	s.Status, s.Bytes = resp.StatusCode, int(n)
	s.XCache, s.CfID, s.CfPop = resp.Header.Get("X-Cache"), resp.Header.Get("X-Amz-Cf-Id"), resp.Header.Get("X-Amz-Cf-Pop")
	return s, err
}

func msSince(a, b time.Time) float64 { return float64(b.Sub(a).Microseconds()) / 1000 }

var budgets = map[string]float64{"hit": 100, "warm": 300, "cold": 2000}

func runSummarize(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: spike-measure summarize samples.jsonl")
	}
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer f.Close()
	byLabel := map[string][]sample{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var s sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return err
		}
		byLabel[s.Label] = append(byLabel[s.Label], s)
	}
	labels := make([]string, 0, len(byLabel))
	for l := range byLabel {
		labels = append(labels, l)
	}
	sort.Strings(labels)
	fmt.Println("| label | n | errors | p50 TTFB ms | p95 TTFB ms | p99 TTFB ms | budget ms | result |")
	fmt.Println("|---|---|---|---|---|---|---|---|")
	for _, l := range labels {
		var ttfb []float64
		errs := 0
		for _, s := range byLabel[l] {
			if s.Error != "" || s.Status != 200 {
				errs++
				continue
			}
			ttfb = append(ttfb, s.TTFBms)
		}
		slices.Sort(ttfb)
		budget, result := "-", "-"
		for kind, b := range budgets {
			if hasSuffix(l, "/"+kind) && len(ttfb) > 0 {
				budget = fmt.Sprint(b)
				result = "pass"
				if quantile(ttfb, 0.95) > b {
					result = "FAIL"
				}
			}
		}
		fmt.Printf("| %s | %d | %d | %.1f | %.1f | %.1f | %s | %s |\n", l, len(byLabel[l]), errs, quantile(ttfb, 0.5), quantile(ttfb, 0.95), quantile(ttfb, 0.99), budget, result)
	}
	return sc.Err()
}

func hasSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}

// quantile uses the nearest-rank method on sorted values.
func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(float64(len(sorted))*q+0.999999) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}
