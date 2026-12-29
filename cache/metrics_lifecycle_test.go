package cache_test

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/anatolykoptev/go-kit/cache"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/goleak"
)

// Lifecycle guards for the WithMetrics ↔ finalizer interaction (issue #230):
//
//   - Close() must unregister every gokit_cache_* collector, so the
//     WithMetrics name can be reused on the same Registerer after Close.
//   - The metric closures must hold only a weak reference to the Cache, so
//     the Registerer does not pin it and the runtime.SetFinalizer safety net
//     in New still fires for a metrics-enabled cache dropped without Close().
//
// Mutation: revert either half and the matching test goes RED (assertion,
// not a compile error) —
//
//	(a) capture c strongly in one closure again, e.g. the hitsL1 body as
//	    `func() float64 { return float64(c.hits.Load()) }` →
//	    TestMetricsCache_DroppedWithoutClose_FinalizerFires fails: the
//	    Registerer keeps c alive, the finalizer never runs, and the cleanup
//	    goroutine survives 10s of forced GC.
//	(b) drop the c.metricsUnregister() call in Cache.Close →
//	    TestMetricsCache_CloseUnregistersSeries fails: gokit_cache_* families
//	    remain after Close, and the second New on the same Registerer panics
//	    on duplicate registration.

// cacheSeriesOn reports whether reg currently carries any gokit_cache_*
// metric family. A Gather error is returned so callers can fail loudly
// instead of passing on a broken registry.
func cacheSeriesOn(reg *prometheus.Registry) (bool, error) {
	mfs, err := reg.Gather()
	if err != nil {
		return false, err
	}
	for _, mf := range mfs {
		if strings.HasPrefix(mf.GetName(), "gokit_cache_") {
			return true, nil
		}
	}
	return false, nil
}

func TestMetricsCache_CloseUnregistersSeries(t *testing.T) {
	reg := prometheus.NewRegistry()
	c := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "lc"),
	})

	mfs := gather(t, reg)
	if _, ok := mfs["gokit_cache_size"]; !ok {
		t.Fatalf("gokit_cache_size not registered after New (have: %v)", keys(mfs))
	}

	c.Close()

	// Close must have removed EVERY gokit_cache_* family from the registry.
	for name := range gather(t, reg) {
		if strings.HasPrefix(name, "gokit_cache_") {
			t.Errorf("metric family %q still registered after Close", name)
		}
	}

	// The name is free again: a second Cache on the SAME registry with the
	// same WithMetrics name must not panic, and its series must reappear.
	// A duplicate-registration panic is converted into an assertion failure.
	var c2 *cache.Cache
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("second cache.New(WithMetrics(reg, %q)) panicked after Close — Close did not unregister the collectors: %v", "lc", r)
			}
		}()
		c2 = cache.New(cache.Config{
			L1MaxItems: 10,
			L1TTL:      time.Minute,
			Metrics:    cache.WithMetrics(reg, "lc"),
		})
	}()
	defer c2.Close()

	mfs = gather(t, reg)
	if _, ok := mfs["gokit_cache_size"]; !ok {
		t.Fatalf("gokit_cache_size not re-registered by the second New (have: %v)", keys(mfs))
	}
	if findMetric(mfs["gokit_cache_size"], map[string]string{"cache": "lc"}) == nil {
		t.Error("re-registered gokit_cache_size sample missing cache=lc label")
	}
}

func TestMetricsCache_DroppedWithoutClose_FinalizerFires(t *testing.T) {
	// Snapshot every goroutine alive right now (foreign runtime goroutines,
	// leftovers from earlier tests) so the poll below flags ONLY this test's
	// cache goroutine. Deliberately NO defer c.Close(): the whole point is
	// that the finalizer — not an explicit Close — reclaims the dropped
	// metrics-enabled cache.
	opt := goleak.IgnoreCurrent()

	reg := prometheus.NewRegistry()

	// Nested scope: the metrics-enabled Cache becomes unreachable when the
	// func returns. With weak metric closures the Registerer no longer pins
	// it, so the runtime finalizer registered by New can fire and call
	// Close() — stopping the cleanup goroutine AND unregistering the series.
	func() {
		c := cache.New(cache.Config{
			L1MaxItems: 10,
			L1TTL:      time.Minute,
			Metrics:    cache.WithMetrics(reg, "fin"),
		})
		_ = c
	}()

	// Finalizers run asynchronously in a dedicated goroutine after GC, so
	// poll: force GC, then wait for BOTH the cleanup goroutine to exit AND
	// the finalizer's Close to unregister the series. (The goroutine can
	// also exit via its weak-nil tick path a hair before the finalizer
	// runs, so the registry is polled alongside goleak.)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
		if goleak.Find(opt) == nil {
			present, err := cacheSeriesOn(reg)
			if err != nil {
				t.Fatalf("Gather: %v", err)
			}
			if !present {
				return
			}
		}
	}
	t.Fatalf("metrics-enabled cache dropped without Close() was not reclaimed by the finalizer safety net: after 10s of forced GC the cleanup goroutine (cache.New.func1) is still alive or gokit_cache_* series are still registered — the Registerer must not pin the Cache (metric closures must hold weak references) and the finalizer's Close must unregister")
}

// failUnregisterRegisterer wraps a real prometheus.Registry but overrides
// Unregister to count calls and always return false WITHOUT removing the
// collector — a Registerer with a permanent removal failure, the worst case
// of the contract documented on registerCacheMetrics.
type failUnregisterRegisterer struct {
	*prometheus.Registry
	unregisterCalls int
}

func (f *failUnregisterRegisterer) Unregister(c prometheus.Collector) bool {
	f.unregisterCalls++
	return false
}

// Mutation: removing the sync.Once in registerCacheMetrics (calling the
// unregister loop on every invocation) makes this test fail by assertion —
// the second Close re-runs the loop and unregisterCalls grows.
func TestMetricsUnregister_OnceIsFinal_NoRetry(t *testing.T) {
	reg := &failUnregisterRegisterer{Registry: prometheus.NewRegistry()}
	c := cache.New(cache.Config{
		L1MaxItems: 10,
		L1TTL:      time.Minute,
		Metrics:    cache.WithMetrics(reg, "once"),
	})

	// Close invokes the unregister func unconditionally on every call (it
	// has no guard of its own over c.metricsUnregister — see Cache.Close),
	// so the sync.Once inside the unregister body is the ONLY guard under
	// test here: a second Close re-invokes the func, and only the once can
	// keep it a no-op. (registerCacheMetrics itself is unexported and this
	// is the external test package, so the func cannot be built directly.)
	c.Close()
	first := reg.unregisterCalls
	if first == 0 {
		t.Fatal("first Close made no Unregister calls — the unregister loop did not run at all")
	}

	c.Close()
	if reg.unregisterCalls != first {
		t.Errorf("second Close retried Unregister: count grew from %d to %d — the once-guarded unregister must be final (no retry)",
			first, reg.unregisterCalls)
	}
}
