// Package metrics defines the Prometheus collectors exported at /metrics and
// scraped by VictoriaMetrics. All labels are bounded sets (service, path_group,
// rating, device, nav_type (load/soft), protocol, cf_cache status) so cardinality stays flat;
// high-cardinality detail (metric_id, cf_colo, the Web Vitals attribution) goes
// to Loki instead.
package metrics

import (
	"strconv"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Buckets per design §8.
var (
	bucketsLCP  = []float64{500, 1000, 1500, 2000, 2500, 3000, 4000, 5000, 7500, 10000}
	bucketsINP  = []float64{50, 100, 150, 200, 300, 400, 500, 750, 1000}
	bucketsCLS  = []float64{0.05, 0.1, 0.15, 0.25, 0.4, 0.6, 1.0}
	bucketsFCP  = []float64{500, 1000, 1500, 1800, 2500, 3000, 4000}
	bucketsTTFB = []float64{100, 200, 400, 600, 800, 1000, 1500, 2000, 3000}

	bucketsNavMS    = []float64{5, 10, 20, 50, 100, 200, 500, 1000, 2000}
	bucketsNavLoad  = []float64{250, 500, 1000, 1500, 2000, 3000, 4000, 6000, 8000, 10000, 15000}
	bucketsNavBytes = []float64{1024, 4096, 16384, 65536, 262144, 1048576, 4194304}

	bucketsParse = prometheus.DefBuckets
)

// Metrics owns every collector and registers them on a dedicated registry.
type Metrics struct {
	Registry *prometheus.Registry

	// Core Web Vitals histograms keyed by metric name (LCP/INP/CLS/FCP/TTFB).
	webVitals map[string]*prometheus.HistogramVec

	navDNS      *prometheus.HistogramVec
	navTCP      *prometheus.HistogramVec
	navTLS      *prometheus.HistogramVec
	navRequest  *prometheus.HistogramVec
	navResponse *prometheus.HistogramVec
	navTransfer *prometheus.HistogramVec
	navDCL      *prometheus.HistogramVec
	navLoad     *prometheus.HistogramVec

	cfCacheTotal  *prometheus.CounterVec
	pageviewTotal *prometheus.CounterVec
	countryTotal  *prometheus.CounterVec
	asnTotal      *prometheus.CounterVec

	// Opt-in per service (rum-config.json "features"); see config.FeatureReferrer
	// and config.FeatureAuth.
	referrerTotal       *prometheus.CounterVec
	pageviewAuthTotal   *prometheus.CounterVec
	viewportTotal       *prometheus.CounterVec
	browserVersionTotal *prometheus.CounterVec
	osVersionTotal      *prometheus.CounterVec
	engagementSeconds   *prometheus.CounterVec
	engagementReached   *prometheus.CounterVec

	// Page views from browsers with Global Privacy Control (feature gpc_counts).
	// Kept apart from rum_pageview_total because they carry no OS/browser.
	pageviewGPCTotal *prometheus.CounterVec

	receivedTotal  *prometheus.CounterVec
	parseSeconds   prometheus.Histogram
	lokiPushErrors prometheus.Counter
}

var (
	wvLabels       = []string{"service", "path_group", "rating", "device"}
	navLabels      = []string{"service", "path_group", "device", "protocol"}
	navRespLabels  = []string{"service", "path_group", "device", "protocol", "cf_cache"}
	cfCacheLabels  = []string{"service", "path_group", "status", "protocol", "device"}
	pageviewLabels = []string{"service", "path_group", "device", "os", "browser", "nav_type"}
	countryLabels  = []string{"service", "country"}
	asnLabels      = []string{"service", "asn"}
	referrerLabels = []string{"service", "path_group", "referrer"}
	authLabels     = []string{"service", "path_group", "auth", "nav_type"}
	viewportLabels = []string{"service", "device", "viewport"}
	browserVerLbls = []string{"service", "browser", "major"}
	osVerLabels    = []string{"service", "os", "major"}
	engageLabels   = []string{"service", "path_group"}
	reachedLabels  = []string{"service", "path_group", "ge"}
	gpcPVLabels    = []string{"service", "path_group", "nav_type"}
)

// EngagementThresholds are the visible-time marks (seconds) counted by
// rum_engagement_reached_total{ge="..."}: one increment when a page view's
// visible time first reaches the mark.
var EngagementThresholds = []int{10, 30, 60, 180, 600}

// New builds and registers all collectors.
func New() *Metrics {
	reg := prometheus.NewRegistry()
	fac := promauto.With(reg)

	newWV := func(name string, buckets []float64) *prometheus.HistogramVec {
		return fac.NewHistogramVec(prometheus.HistogramOpts{
			Name:    name,
			Help:    "Core Web Vitals: " + name,
			Buckets: buckets,
		}, wvLabels)
	}
	newNav := func(name, help string, buckets []float64, labels []string) *prometheus.HistogramVec {
		return fac.NewHistogramVec(prometheus.HistogramOpts{
			Name:    name,
			Help:    help,
			Buckets: buckets,
		}, labels)
	}

	m := &Metrics{
		Registry: reg,
		webVitals: map[string]*prometheus.HistogramVec{
			"LCP":  newWV("web_vitals_lcp_milliseconds", bucketsLCP),
			"INP":  newWV("web_vitals_inp_milliseconds", bucketsINP),
			"CLS":  newWV("web_vitals_cls_score", bucketsCLS),
			"FCP":  newWV("web_vitals_fcp_milliseconds", bucketsFCP),
			"TTFB": newWV("web_vitals_ttfb_milliseconds", bucketsTTFB),
		},
		navDNS:      newNav("rum_nav_dns_milliseconds", "DNS lookup time", bucketsNavMS, navLabels),
		navTCP:      newNav("rum_nav_tcp_milliseconds", "TCP connect time", bucketsNavMS, navLabels),
		navTLS:      newNav("rum_nav_tls_milliseconds", "TLS handshake time", bucketsNavMS, navLabels),
		navRequest:  newNav("rum_nav_request_milliseconds", "Request send time", bucketsNavMS, navLabels),
		navResponse: newNav("rum_nav_response_milliseconds", "Response transfer time", bucketsNavMS, navRespLabels),
		navTransfer: newNav("rum_nav_transfer_bytes", "HTML transfer size", bucketsNavBytes, navLabels),
		navDCL:      newNav("rum_nav_dcl_milliseconds", "Navigation start to DOMContentLoaded end", bucketsNavLoad, navLabels),
		navLoad:     newNav("rum_nav_load_milliseconds", "Navigation start to load event end (page load)", bucketsNavLoad, navLabels),
		cfCacheTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_cf_cache_total",
			Help: "Cloudflare cache status counts",
		}, cfCacheLabels),
		pageviewTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_pageview_total",
			Help: "Page views by device, OS and browser (one per navigation event with nav_type=load, and one per SPA route change with nav_type=soft)",
		}, pageviewLabels),
		// country/asn kept in their own low-dimensional counters so their
		// ~country and ~ASN cardinality never multiplies the other label sets.
		countryTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_country_total",
			Help: "Page loads by visitor country (CF edge geo; no IP stored)",
		}, countryLabels),
		asnTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_asn_total",
			Help: "Page loads by visitor AS number (CF edge; no IP stored)",
		}, asnLabels),
		referrerTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_referrer_total",
			Help: "Fresh document loads (not reloads or back/forward) by referrer: direct, internal, search or other",
		}, referrerLabels),
		pageviewAuthTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_pageview_auth_total",
			Help: "Page views (document loads and SPA route changes) by whether the viewer is logged in (in/out/unknown)",
		}, authLabels),
		viewportTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_viewport_total",
			Help: "Document loads by viewport width bucket",
		}, viewportLabels),
		browserVersionTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_browser_version_total",
			Help: "Document loads by browser and its major version",
		}, browserVerLbls),
		osVersionTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_os_version_total",
			Help: "Document loads by OS and its major version (unknown where the browser does not tell)",
		}, osVerLabels),
		engagementSeconds: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_engagement_seconds_total",
			Help: "Seconds page views were visible (divide by page views for the average)",
		}, engageLabels),
		engagementReached: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_engagement_reached_total",
			Help: "Page views whose visible time reached ge seconds",
		}, reachedLabels),
		pageviewGPCTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_pageview_gpc_total",
			Help: "Page views from browsers with Global Privacy Control (no OS/browser/geo; add to rum_pageview_total for all page views)",
		}, gpcPVLabels),
		receivedTotal: fac.NewCounterVec(prometheus.CounterOpts{
			Name: "rum_collector_received_total",
			Help: "Collected events by kind and status (ok/parse_error/label_rejected/gpc_dropped)",
		}, []string{"kind", "status"}),
		parseSeconds: fac.NewHistogram(prometheus.HistogramOpts{
			Name:    "rum_collector_parse_seconds",
			Help:    "Time to parse and record a /collect event",
			Buckets: bucketsParse,
		}),
		lokiPushErrors: fac.NewCounter(prometheus.CounterOpts{
			Name: "rum_collector_loki_push_errors_total",
			Help: "Loki push failures",
		}),
	}
	return m
}

// WebVitalLabels carries the bounded label set for a Core Web Vitals observation.
type WebVitalLabels struct {
	Service, PathGroup, Rating, Device string
}

// ObserveWebVital records one Core Web Vitals metric. Unknown metric names are
// ignored. Returns false if the metric name was not recognized.
func (m *Metrics) ObserveWebVital(name string, value float64, l WebVitalLabels) bool {
	h, ok := m.webVitals[name]
	if !ok {
		return false
	}
	h.WithLabelValues(l.Service, l.PathGroup, l.Rating, l.Device).Observe(value)
	return true
}

// NavLabels carries the bounded label set for navigation-timing observations.
type NavLabels struct {
	Service, PathGroup, Device, Protocol, CFCache string
}

// ObserveNav records the navigation-timing histograms for one navigation event.
func (m *Metrics) ObserveNav(l NavLabels, dns, tcp, tls, request, response, transferBytes float64) {
	m.navDNS.WithLabelValues(l.Service, l.PathGroup, l.Device, l.Protocol).Observe(dns)
	m.navTCP.WithLabelValues(l.Service, l.PathGroup, l.Device, l.Protocol).Observe(tcp)
	m.navTLS.WithLabelValues(l.Service, l.PathGroup, l.Device, l.Protocol).Observe(tls)
	m.navRequest.WithLabelValues(l.Service, l.PathGroup, l.Device, l.Protocol).Observe(request)
	m.navResponse.WithLabelValues(l.Service, l.PathGroup, l.Device, l.Protocol, l.CFCache).Observe(response)
	m.navTransfer.WithLabelValues(l.Service, l.PathGroup, l.Device, l.Protocol).Observe(transferBytes)
}

// ObserveLoad records the DOMContentLoaded and load-event histograms. A value
// of 0 or less means the page was hidden before that point and is skipped.
func (m *Metrics) ObserveLoad(l NavLabels, dcl, load float64) {
	if dcl > 0 {
		m.navDCL.WithLabelValues(l.Service, l.PathGroup, l.Device, l.Protocol).Observe(dcl)
	}
	if load > 0 {
		m.navLoad.WithLabelValues(l.Service, l.PathGroup, l.Device, l.Protocol).Observe(load)
	}
}

// IncCFCache increments the Cloudflare cache-status counter.
func (m *Metrics) IncCFCache(service, pathGroup, status, protocol, device string) {
	m.cfCacheTotal.WithLabelValues(service, pathGroup, status, protocol, device).Inc()
}

// IncPageview increments the page-view counter that carries OS/browser
// distribution (kept off the histograms to protect their cardinality). It is
// incremented once per document load and once per SPA route change
// (nav_type="soft").
func (m *Metrics) IncPageview(service, pathGroup, device, os, browser, navType string) {
	m.pageviewTotal.WithLabelValues(service, pathGroup, device, os, browser, navType).Inc()
}

// IncCountry increments the per-page-load counter for the visitor country.
func (m *Metrics) IncCountry(service, country string) {
	m.countryTotal.WithLabelValues(service, country).Inc()
}

// IncASN increments the per-page-load counter for the visitor AS number.
func (m *Metrics) IncASN(service, asn string) {
	m.asnTotal.WithLabelValues(service, asn).Inc()
}

// IncReferrer increments the per-document-load counter for the referrer group.
func (m *Metrics) IncReferrer(service, pathGroup, referrer string) {
	m.referrerTotal.WithLabelValues(service, pathGroup, referrer).Inc()
}

// IncPageviewAuth increments the page-view counter split by login state.
func (m *Metrics) IncPageviewAuth(service, pathGroup, auth, navType string) {
	m.pageviewAuthTotal.WithLabelValues(service, pathGroup, auth, navType).Inc()
}

// IncViewport increments the per-document-load counter for the viewport bucket.
func (m *Metrics) IncViewport(service, device, viewport string) {
	m.viewportTotal.WithLabelValues(service, device, viewport).Inc()
}

// IncVersions increments the per-document-load browser and OS version counters.
func (m *Metrics) IncVersions(service, browser, browserMajor, os, osMajor string) {
	m.browserVersionTotal.WithLabelValues(service, browser, browserMajor).Inc()
	m.osVersionTotal.WithLabelValues(service, os, osMajor).Inc()
}

// AddEngagement records one report of visible time for a page view: visible is
// the time since the previous report, total the page view's time so far (both
// seconds). Each threshold that total passes in this report is counted once.
func (m *Metrics) AddEngagement(service, pathGroup string, visible, total float64) {
	m.engagementSeconds.WithLabelValues(service, pathGroup).Add(visible)
	prev := total - visible
	for _, th := range EngagementThresholds {
		t := float64(th)
		if prev < t && total >= t {
			m.engagementReached.WithLabelValues(service, pathGroup, itoa(th)).Inc()
		}
	}
}

// IncPageviewGPC increments the page-view counter for GPC browsers.
func (m *Metrics) IncPageviewGPC(service, pathGroup, navType string) {
	m.pageviewGPCTotal.WithLabelValues(service, pathGroup, navType).Inc()
}

// IncReceived records a /collect outcome (status = ok/parse_error/label_rejected/gpc_dropped).
func (m *Metrics) IncReceived(kind, status string) {
	m.receivedTotal.WithLabelValues(kind, status).Inc()
}

// ObserveParse records how long parsing+recording an event took, in seconds.
func (m *Metrics) ObserveParse(seconds float64) { m.parseSeconds.Observe(seconds) }

// IncLokiPushError increments the Loki push error counter.
func (m *Metrics) IncLokiPushError() { m.lokiPushErrors.Inc() }

func itoa(i int) string { return strconv.Itoa(i) }
