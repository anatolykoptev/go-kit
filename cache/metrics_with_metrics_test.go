package cache_test

import (
	"context"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anatolykoptev/go-kit/cache"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"go.uber.org/goleak"
)

// cacheNewGoroutineFrame is the stack frame of the background cleanup
// goroutine launched by cache.New (the `go func() { ... }()` at cache.go:~128).
// It is the goroutine that gets orphaned when construction is reordered to
// start it before registerCacheMetrics and a duplicate-name panic then aborts
// New before it returns the *Cache to the caller.
const cacheNewGoroutineFrame = "github.com/anatolykoptev/go-kit/cache.New.func1"

// gather returns the metric families currently registered on reg, indexed by
// metric family name. Helper for the WithMetrics tests below.
func gather(t *testing.T, reg *prometheus.Registry) map[string]*dto.MetricFamily {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	out := make(map[string]*dto.MetricFamily, len(mfs))
	for _, mf := range mfs {
		out[mf.GetName()] = mf
	}
	return out
}

// findMetric looks up a single sample within an MF by matching all of want's
// labels (subset match — extra labels on the metric are ignored when iterating
// but every want key MUST be present with the want value).
func findMetric(mf *dto.MetricFamily, want map[string]string) *dto.Metric {
	for _, m := range mf.GetMetric() {
		match := true
		for wk, wv := range want {
			found := false
			for _, lp := range m.GetLabel() {
				if lp.GetName() == wk && lp.GetValue() == wv {
					found = true
					break
				}
			}
			if !found {
				match = false
				break
			}
		}
		if match {
			return m
		}
	}
	return nil
}

func TestWithMetrics_RegistersCountersOnce(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "unit"),
	})
	defer c.Close()

	mfs := gather(t, reg)
	for _, want := range []string{
		"gokit_cache_hits_total",
		"gokit_cache_misses_total",
		"gokit_cache_evictions_total",
		"gokit_cache_size",
	} {
		if _, ok := mfs[want]; !ok {
			t.Errorf("metric %q not registered (have: %v)", want, keys(mfs))
		}
	}

	// Each MF must carry the cache=<name> const-label on every sample.
	for name, mf := range mfs {
		if !strings.HasPrefix(name, "gokit_cache_") {
			continue
		}
		for _, m := range mf.GetMetric() {
			if findMetric(mf, map[string]string{"cache": "unit"}) == nil {
				t.Errorf("metric %q sample missing cache=unit label: %v", name, m.GetLabel())
			}
		}
	}
}

func TestWithMetrics_HitMissCounters(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "hm"),
	})
	defer c.Close()

	ctx := context.Background()
	c.Set(ctx, "k1", []byte("v1"))

	// 3 hits.
	for range 3 {
		if _, ok := c.Get(ctx, "k1"); !ok {
			t.Fatal("expected hit")
		}
	}
	// 2 misses.
	for _, k := range []string{"miss1", "miss2"} {
		if _, ok := c.Get(ctx, k); ok {
			t.Fatalf("expected miss for %s", k)
		}
	}

	mfs := gather(t, reg)
	hits := findMetric(mfs["gokit_cache_hits_total"], map[string]string{"cache": "hm", "tier": "L1"})
	if hits == nil {
		t.Fatal("L1 hits metric not found")
	}
	if got := hits.GetCounter().GetValue(); got != 3 {
		t.Errorf("L1 hits = %v, want 3", got)
	}

	misses := findMetric(mfs["gokit_cache_misses_total"], map[string]string{"cache": "hm", "tier": "L1"})
	if misses == nil {
		t.Fatal("L1 misses metric not found")
	}
	if got := misses.GetCounter().GetValue(); got != 2 {
		t.Errorf("L1 misses = %v, want 2", got)
	}

	// L1 size gauge mirrors Stats().L1Size.
	size := findMetric(mfs["gokit_cache_size"], map[string]string{"cache": "hm"})
	if size == nil {
		t.Fatal("size gauge not found")
	}
	if got, want := size.GetGauge().GetValue(), float64(c.Stats().L1Size); got != want {
		t.Errorf("size = %v, want %v", got, want)
	}
}

func TestWithMetrics_DistinctNamesNoConflict(t *testing.T) {
	reg := prometheus.NewRegistry()

	cA := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "A"),
	})
	defer cA.Close()

	// Second cache on the SAME registerer with a distinct name must not panic.
	cB := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "B"),
	})
	defer cB.Close()

	ctx := context.Background()
	cA.Set(ctx, "ka", []byte("va"))
	_, _ = cA.Get(ctx, "ka") // 1 L1 hit on A
	_, _ = cB.Get(ctx, "kb") // 1 L1 miss on B

	mfs := gather(t, reg)
	hitsA := findMetric(mfs["gokit_cache_hits_total"], map[string]string{"cache": "A", "tier": "L1"})
	hitsB := findMetric(mfs["gokit_cache_hits_total"], map[string]string{"cache": "B", "tier": "L1"})
	if hitsA == nil || hitsB == nil {
		t.Fatalf("missing per-cache hit samples: A=%v B=%v", hitsA, hitsB)
	}
	if got := hitsA.GetCounter().GetValue(); got != 1 {
		t.Errorf("A hits = %v, want 1", got)
	}
	if got := hitsB.GetCounter().GetValue(); got != 0 {
		t.Errorf("B hits = %v, want 0", got)
	}

	missesB := findMetric(mfs["gokit_cache_misses_total"], map[string]string{"cache": "B", "tier": "L1"})
	if missesB == nil {
		t.Fatal("B miss sample missing")
	}
	if got := missesB.GetCounter().GetValue(); got != 1 {
		t.Errorf("B misses = %v, want 1", got)
	}
}

func TestWithMetrics_DuplicateNameSameRegPanics(t *testing.T) {
	// Deterministic guard for the cache.New construction-order fix
	// (registerCacheMetrics BEFORE the cleanup goroutine + finalizer).
	//
	// On the BROKEN order (goroutine started before registration), a
	// duplicate-name panic during registerCacheMetrics orphans the just-
	// launched cleanup goroutine: the second *Cache is never returned to
	// the caller, so only the runtime finalizer can reclaim it. The
	// finalizer is GC-driven, so under CI's default GOGC it may fire
	// before goleak's end-of-package check and close the orphaned
	// goroutine — masking the leak and leaving the regression GREEN even
	// on reverted code (synthetic-green). Two measures make this guard
	// deterministic under the plain preflight command (no GOGC=off):
	//
	//   1. debug.SetGCPercent(-1) for the test window stops the finalizer
	//      from running inside this test, so the orphaned goroutine stays
	//      alive and detectable regardless of the caller's GOGC.
	//   2. goleak.IgnoreCurrent() snapshots every goroutine alive right
	//      before the second cache.New (including c1's cleanup goroutine
	//      and any lingering goroutines from prior -count iterations),
	//      so goleak.Find flags ONLY a goroutine newly launched by the
	//      panicking cache.New. The error is then scoped to the
	//      cache.New.func1 frame so foreign runtime/parallel-test
	//      goroutines never cause a false failure.
	//
	// On the FIXED order no goroutine is launched on the panic path, so
	// goleak.Find returns nil and the assertion holds.
	prev := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(prev)

	reg := prometheus.NewRegistry()
	c1 := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "dup"),
	})
	defer c1.Close()

	// Snapshot every goroutine alive right now (c1's cleanup goroutine,
	// runtime goroutines, any leftovers from prior -count iterations) so
	// goleak.Find below reports ONLY a goroutine newly started by the
	// panicking second cache.New.
	ignore := goleak.IgnoreCurrent()

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic on duplicate metric name")
		}
		err := goleak.Find(ignore)
		if err == nil {
			return
		}
		if !strings.Contains(err.Error(), cacheNewGoroutineFrame) {
			// A non-cache.New goroutine appeared (foreign runtime / parallel
			// test noise) — not the regression we are guarding; ignore it.
			return
		}
		t.Fatalf("cleanup goroutine leaked on duplicate-name panic "+
			"(construction order regressed — registerCacheMetrics must "+
			"run BEFORE the cleanup goroutine is launched):\n%v", err)
	}()

	// Same name on the same registry: prometheus.MustRegister panics.
	_ = cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "dup"),
	})
	t.Fatal("expected panic before reaching this line")
}

func TestWithMetrics_NilRegSkips(t *testing.T) {
	// WithMetrics(nil, "x") returns nil — Cache.New treats nil Metrics as
	// disabled (no registration, no panic).
	if mc := cache.WithMetrics(nil, "x"); mc != nil {
		t.Errorf("WithMetrics(nil, x) = %v, want nil", mc)
	}
	if mc := cache.WithMetrics(prometheus.NewRegistry(), ""); mc != nil {
		t.Errorf("WithMetrics(reg, \"\") = %v, want nil", mc)
	}

	// Constructing with a nil *MetricsConfig must not panic and must register
	// nothing on a fresh, separately-passed registerer.
	reg := prometheus.NewRegistry()
	c := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(nil, "skipped"),
	})
	defer c.Close()
	if mfs, err := reg.Gather(); err != nil || len(mfs) != 0 {
		t.Errorf("expected empty registry, got %d families err=%v", len(mfs), err)
	}
}

func TestWithMetrics_DisabledByDefault(t *testing.T) {
	// Default Config — no Metrics set — must register nothing on a custom
	// registry that the cache never touches.
	reg := prometheus.NewRegistry()
	c := cache.New(cache.Config{L1MaxItems: 10, L1TTL: time.Minute})
	defer c.Close()

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(mfs) != 0 {
		t.Errorf("expected 0 metric families on untouched registry, got %d: %v", len(mfs), keys2(mfs))
	}

	// Cache itself must still function normally.
	ctx := context.Background()
	c.Set(ctx, "k", []byte("v"))
	if _, ok := c.Get(ctx, "k"); !ok {
		t.Error("Get returned !ok with metrics disabled — backward compat broken")
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func keys2(mfs []*dto.MetricFamily) []string {
	out := make([]string, 0, len(mfs))
	for _, mf := range mfs {
		out = append(out, mf.GetName())
	}
	return out
}

// unregisterFailRegistry is a prometheus.Registerer that registers for real
// but always reports Unregister as failed, mimicking a custom Registerer
// whose removal path silently does nothing.
type unregisterFailRegistry struct {
	*prometheus.Registry
}

func (r *unregisterFailRegistry) Unregister(prometheus.Collector) bool {
	return false
}

// capturedLog records slog messages per level. Installed with slog.SetDefault
// and restored in t.Cleanup; tests using it must not call t.Parallel.
type capturedLog struct {
	mu     sync.Mutex
	levels map[slog.Level][]string
}

func newCapturedLog(t *testing.T) *capturedLog {
	t.Helper()
	cl := &capturedLog{levels: map[slog.Level][]string{}}
	prev := slog.Default()
	slog.SetDefault(slog.New(cl))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return cl
}

func (c *capturedLog) Enabled(context.Context, slog.Level) bool { return true }

func (c *capturedLog) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	msg := r.Message
	r.Attrs(func(a slog.Attr) bool {
		msg += " " + a.Key + "=" + a.Value.String()
		return true
	})
	c.levels[r.Level] = append(c.levels[r.Level], msg)
	return nil
}

func (c *capturedLog) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *capturedLog) WithGroup(string) slog.Handler      { return c }

func (c *capturedLog) count(level slog.Level, substr string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, msg := range c.levels[level] {
		if strings.Contains(msg, substr) {
			n++
		}
	}
	return n
}

// Mutation: dropping the false-count check in the unregister closure makes
// this fail by assertion.
func TestWithMetrics_UnregisterFailureIsLogged(t *testing.T) {
	cl := newCapturedLog(t)
	reg := &unregisterFailRegistry{Registry: prometheus.NewRegistry()}

	c := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "failingreg"),
	})
	c.Close()

	if got := cl.count(slog.LevelWarn, "not registered on unregister"); got != 1 {
		t.Fatalf("warn records about failed unregister = %d, want exactly 1", got)
	}
	if got := cl.count(slog.LevelWarn, "name=failingreg"); got != 1 {
		t.Fatalf("warn records naming the cache = %d, want exactly 1", got)
	}
}

func TestWithMetrics_DoubleCloseDoesNotWarnTwice(t *testing.T) {
	// Failing registerer: the single-run body warns once; the second Close
	// must be a silent no-op, not a second warning.
	cl := newCapturedLog(t)
	reg := &unregisterFailRegistry{Registry: prometheus.NewRegistry()}

	c := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "doubleclose"),
	})
	c.Close()
	c.Close()

	if got := cl.count(slog.LevelWarn, "not registered on unregister"); got != 1 {
		t.Fatalf("warn records after double Close = %d, want exactly 1", got)
	}

	// Plain real registry: Unregister succeeds, so even a double Close
	// logs nothing at all.
	regOK := prometheus.NewRegistry()
	cOK := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(regOK, "doubleclose-ok"),
	})
	cOK.Close()
	cOK.Close()

	if got := cl.count(slog.LevelWarn, ""); got != 1 {
		t.Fatalf("total warn records = %d, want exactly 1 (only the failing registerer)", got)
	}
}
