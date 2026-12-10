package controllers

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// grafanaHTTPClient 服务端拉看板列表专用：NodePort 内网直连，超时封顶防拖死请求。
var grafanaHTTPClient = &http.Client{Timeout: 10 * time.Second}

// GetGrafanaDashboards 服务端代拉 Grafana 看板列表（/api/search?type=dash-db）。
// 浏览器不能直连反代后的 Grafana API：Grafana 自身登录态独立于 mutong，
// 未登录时 /grafana/api/* 会 302 到 /login（HTML），前端 JSON 解析必炸
// （2026-12-10 线上实测 "The string did not match the expected pattern"）。
// 故列表改由 mutong 服务端用配置凭据（server.grafanaUser/grafanaPassword，
// 建议只读 Viewer 账号）Basic Auth 拉取；未配凭据或上游失败返回 503 + 明确错误。
// 看板内容仍走新窗口 + Grafana 自身登录，不经此接口。
func (c *MonitoringController) GetGrafanaDashboards(ctx *gin.Context) {
	base := strings.TrimRight(strings.TrimSpace(c.grafanaURL), "/")
	if base == "" {
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"error": "server.grafanaURL 未配置"})
		return
	}
	req, err := http.NewRequestWithContext(ctx.Request.Context(), http.MethodGet, base+"/api/search?type=dash-db", nil)
	if err != nil {
		ctx.JSON(http.StatusBadGateway, gin.H{"error": "构造 Grafana 请求失败: " + err.Error()})
		return
	}
	if c.grafanaUser != "" {
		req.SetBasicAuth(c.grafanaUser, c.grafanaPassword)
	}
	resp, err := grafanaHTTPClient.Do(req)
	if err != nil {
		c.logger.Warn("Grafana 看板列表上游失败", zap.Error(err))
		ctx.JSON(http.StatusBadGateway, gin.H{"error": "Grafana 不可达: " + err.Error()})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		ctx.JSON(http.StatusBadGateway, gin.H{"error": "Grafana 返回 " + resp.Status + "（请检查 server.grafanaUser/grafanaPassword 是否为有效只读账号）"})
		return
	}
	var boards []gin.H
	if err := json.NewDecoder(resp.Body).Decode(&boards); err != nil {
		ctx.JSON(http.StatusBadGateway, gin.H{"error": "Grafana 响应非 JSON: " + err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, boards)
}
