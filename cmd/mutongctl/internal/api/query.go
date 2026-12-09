package api

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// BuildPath 构造带查询参数的 API 路径，所有值经 url.Values 转义。
// 空值参数自动省略。
func BuildPath(base string, params map[string]string) string {
	if len(params) == 0 {
		return base
	}
	v := url.Values{}
	for k, val := range params {
		if val != "" {
			v.Set(k, val)
		}
	}
	if len(v) == 0 {
		return base
	}
	return base + "?" + v.Encode()
}

// ParseSinceMinutes 把用户时间窗（"15m"/"1h"/"2d"/纯数字分钟）换算为服务端
// 要求的整数分钟。空串返回 0（由调用方决定是否省略参数）。
func ParseSinceMinutes(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n < 0 {
			return 0, fmt.Errorf("since must be positive: %q", s)
		}
		return n, nil
	}
	unit := s[len(s)-1]
	numPart := s[:len(s)-1]
	n, err := strconv.Atoi(numPart)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid since %q: use minutes (30) or duration (15m/1h/2d)", s)
	}
	switch unit {
	case 'm':
		return n, nil
	case 'h':
		return n * 60, nil
	case 'd':
		return n * 1440, nil
	default:
		return 0, fmt.Errorf("invalid since unit %q: use m/h/d", string(unit))
	}
}

// SinceParam 把时间窗换算为分钟字符串；空串原样返回（BuildPath 会省略）。
func SinceParam(s string) (string, error) {
	n, err := ParseSinceMinutes(s)
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", nil
	}
	return strconv.Itoa(n), nil
}

// NormalizeKind 把用户输入的资源类型规范化为服务端要求的首字母大写形式
// （pod→Pod、statefulset→StatefulSet 等）。未知类型原样返回，由服务端报错。
func NormalizeKind(kind string) string {
	k := strings.TrimSpace(kind)
	switch strings.ToLower(k) {
	case "pod":
		return "Pod"
	case "node":
		return "Node"
	case "deployment", "deploy":
		return "Deployment"
	case "statefulset", "sts":
		return "StatefulSet"
	case "daemonset", "ds":
		return "DaemonSet"
	case "service", "svc":
		return "Service"
	case "configmap", "cm":
		return "ConfigMap"
	case "secret":
		return "Secret"
	case "persistentvolumeclaim", "pvc":
		return "PersistentVolumeClaim"
	case "persistentvolume", "pv":
		return "PersistentVolume"
	case "ingress", "ing":
		return "Ingress"
	case "job":
		return "Job"
	case "cronjob":
		return "CronJob"
	case "serviceaccount", "sa":
		return "ServiceAccount"
	case "namespace", "ns":
		return "Namespace"
	case "replicaset", "rs":
		return "ReplicaSet"
	default:
		return k
	}
}

// DefaultTimeRange 返回近 days 天的 RFC3339 时间窗（start, end），
// 用于巡检历史等强制要求 start/end 的端点。
func DefaultTimeRange(days int) (string, string) {
	now := time.Now()
	return now.AddDate(0, 0, -days).Format(time.RFC3339), now.Format(time.RFC3339)
}
