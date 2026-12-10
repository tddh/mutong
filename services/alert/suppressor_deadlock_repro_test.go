package alert

import (
	"sync"
	"testing"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
	diagnosis_models "gitee.com/tddh/mutong/models/diagnosis"
	"go.uber.org/zap"
)

type noopLogger struct{}

func (noopLogger) Debug(string, ...zap.Field) {}
func (noopLogger) Info(string, ...zap.Field)  {}
func (noopLogger) Warn(string, ...zap.Field)  {}
func (noopLogger) Error(string, ...zap.Field) {}
func (noopLogger) Sync() error                { return nil }

// 死锁复现：并发 firing/resolved 在 activeMu→indexMu 与 indexMu→activeMu 交叉等锁。
// 修复前本测试超时失败；修复后（统一锁序）应秒级通过。
func TestSuppressorLockOrderDeadlock(t *testing.T) {
	s := &AlertSuppressor{
		logger:           noopLogger{},
		activeAlerts:     make(map[string]*alert_models.EnrichedAlert),
		bizAppAlertIndex: make(map[string]map[string]struct{}),
		config:           SuppressionConfig{CleanupIntervalSec: 3600, MaxAlertAgeMinutes: 360, TimeWindowSeconds: 14400},
		lastCleanup:      time.Now(),
	}
	mk := func(fp, app string, status string) *alert_models.EnrichedAlert {
		a := &alert_models.EnrichedAlert{Alert: alert_models.Alert{Fingerprint: fp, Status: status}}
		a.BusinessContext.AppName = app
		a.BusinessContext.Namespace = "ns"
		return a
	}
	// 预置：活跃表里有若干下游告警，索引里有对应 key
	for i := 0; i < 8; i++ {
		a := mk(string(rune('a'+i)), "app"+string(rune('a'+i)), "firing")
		a.LastReceivedAt = time.Now()
		s.activeAlerts[a.Fingerprint] = a
		s.bizAppAlertIndex["app"+string(rune('a'+i))+"|ns"] = map[string]struct{}{a.Fingerprint: {}}
	}

	done := make(chan struct{})
	var wg sync.WaitGroup
	stop := make(chan struct{})
	worker := func(fn func(i int)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				fn(i)
			}
		}()
	}
	// resolved 路径：activeMu.Lock → removeFromBizAppIndex → indexMu.Lock
	worker(func(i int) {
		a := mk(string(rune('a'+i%8)), "app"+string(rune('a'+i%8)), "resolved")
		s.updateActiveAlerts(a)
	})
	// firing 因果路径：indexMu.RLock → activeMu.RLock
	worker(func(i int) {
		a := mk("x", "caller", "firing")
		a.BusinessCalls = &diagnosis_models.BusinessAppCalls{Downstreams: []diagnosis_models.BusinessAppRef{{AppName: "app" + string(rune('a'+i%8)), Namespace: "ns"}}}
		s.checkCausalSuppression(a)
	})
	// firing 登记路径：activeMu.Lock → indexMu.Lock
	worker(func(i int) {
		a := mk(string(rune('a'+i%8)), "app"+string(rune('a'+i%8)), "firing")
		s.updateActiveAlerts(a)
	})
	go func() { wg.Wait(); close(done) }()
	go func() { time.Sleep(3 * time.Second); close(stop) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		close(stop)
		t.Fatal("deadlock: workers stuck >10s (lock-order inversion activeMu/indexMu)")
	}
}