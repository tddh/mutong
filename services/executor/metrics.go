package executor

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"
)

// executorPendingPlans 当前待审批计划数（gauge，无标签：只报 pending 当前状态，
// approved/rejected 是历史累计，报出来语义错）。启动即发布 0，避免重启后 No data。
var executorPendingPlans = prometheus.NewGauge(prometheus.GaugeOpts{
	Name: "executor_pending_plans",
	Help: "Current number of execution plans pending manual approval",
})

func init() {
	prometheus.MustRegister(executorPendingPlans)
	executorPendingPlans.Set(0)
}

// publishPendingPlans 每 30s 从审计存储刷新待审批 gauge；随 stopCh 退出。
func (e *K8sExecutor) publishPendingPlans(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
			n, err := e.auditStore.CountPending()
			if err != nil {
				e.logger.Warn("Failed to count pending plans for metrics", zap.Error(err))
				continue
			}
			executorPendingPlans.Set(float64(n))
		}
	}
}
