package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"gitee.com/tddh/mutong/config"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)
// registerGrafanaProxy 把 /grafana/* 同源反代到 Grafana（server.grafanaURL 配置）。
// 浏览器 iframe 跨源直嵌会被 Grafana 的 cookie/嵌入策略挡掉，同源转一手后
// 监控页才能以 /grafana/d/<uid>?kiosk 内嵌看板。
// 鉴权口径：mutong 登录把门——全局 RequireAuthMiddleware 已对非公开路径
// 未登录返回 401 JSON；本函数内再校验 user_id 兜底（同口径 401）。
// 已登录请求由反代注入配置凭据 Basic Auth，浏览器无需再登 Grafana。
// RBAC 策略 admin/operator/viewer 对 /* 的 read 均覆盖本路径。
// 未配置 grafanaURL 时不注册路由（/grafana/* 落 404），前端监控页显示错误态。
func registerGrafanaProxy(engine *gin.Engine, cfg *config.Config, logger *zap.Logger) {
	raw := strings.TrimSpace(cfg.Server.GrafanaURL)
	if raw == "" {
		return
	}
	target, err := url.Parse(raw)
	if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
		logger.Error("server.grafanaURL 非法，跳过 /grafana 反代注册", zap.String("url", raw), zap.Error(err))
		return
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	// 默认 Director 不重写 Host（上游收到的是 mutong 的 Host）；Grafana 以
	// root_url 生成资源链接，Host 对齐上游可避免其按请求 Host 拼出错误地址。
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		req.Host = target.Host
		// 上游 appSubUrl 空、路由挂在根：剥掉 /grafana 前缀再转发，
		// 否则 /grafana/d/<uid> 在上游 404（2026-12-10 实测）。
		// 浏览器侧仍保持子路径（响应 HTML/Location 由 ModifyResponse 加回前缀）。
		req.URL.Path = strings.TrimPrefix(req.URL.Path, "/grafana")
		if req.URL.Path == "" {
			req.URL.Path = "/"
		}
		// redirectTo 保留浏览器侧子路径原样透传：上游登录成功后按它回跳，
		// 回跳的 Location 再由 ModifyResponse 统一加/保前缀，浏览器始终留在子路径。
		// 免二次登录（2026-12-10 用户要求）：mutong 登录把门后，由反代统一注入
		// 配置凭据（server.grafanaUser/grafanaPassword）Basic Auth；浏览器永远
		// 不见 Grafana 登录页。先删浏览器自带 Authorization，防伪造透传上游。
		req.Header.Del("Authorization")
		if cfg.Server.GrafanaUser != "" {
			req.SetBasicAuth(cfg.Server.GrafanaUser, cfg.Server.GrafanaPassword)
		}
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, e error) {
		logger.Warn("grafana 反代上游失败", zap.String("path", r.URL.Path), zap.Error(e))
		w.WriteHeader(http.StatusBadGateway)
	}
	// 上游（appSubUrl 空）未登录 302 到根路径 /login、登录后 302 到 /d/<uid> 等；
	// 经反代后这些根路径 Location 会落到 mutong 自己的路由（/login → mutong 登录页，
	// 2026-12-10 线上实测）。这里把上游重定向的根路径 Location 统一加 /grafana 前缀
	// （/grafana 自身与已带前缀者除外），让浏览器始终留在子路径内。
	proxy.ModifyResponse = func(resp *http.Response) error {
		// Grafana 默认 X-Frame-Options: deny 禁止任何 iframe（与登录态无关）。
		// 反代后 iframe 与 mutong 同源，剥掉该头即可页内内嵌，无需改 Grafana 配置
		// （2026-12-10 用户要求页内内嵌；准入仍由 mutong 登录把门）。
		resp.Header.Del("X-Frame-Options")
		if csp := resp.Header.Get("Content-Security-Policy"); strings.Contains(csp, "frame-ancestors") {
			resp.Header.Del("Content-Security-Policy")
		}
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
			http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		default:
			return nil
		}
		loc := resp.Header.Get("Location")
		if loc == "" {
			return nil
		}
		u, err := url.Parse(loc)
		if err != nil || u.IsAbs() {
			return nil
		}
		if u.Path != "/grafana" && !strings.HasPrefix(u.Path, "/grafana/") {
			u.Path = "/grafana" + u.Path
			resp.Header.Set("Location", u.String())
		}
		return nil
	}
	// Grafana 登录页/看板页 HTML 内是 <base href="/"> 与根相对链接（appSubUrl 空），
	// 子路径反代下资产与 JS 路由会指回 mutong 根。这里把 HTML 的 base 与
	// href="/、src="/ 改写为 /grafana/ 前缀（跳过 // 协议相对与已有前缀），
	// 使登录表单 POST、资产加载、登录后回跳都留在子路径内。仅处理 HTML 响应。
	rewriteHTML := func(resp *http.Response) error {
		if !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
			return nil
		}
		var reader io.Reader = resp.Body
		if resp.Header.Get("Content-Encoding") == "gzip" {
			gz, err := gzip.NewReader(resp.Body)
			if err != nil {
				return nil
			}
			defer gz.Close()
			reader = gz
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			return nil
		}
		out := bytes.ReplaceAll(body, []byte(`<base href="/">`), []byte(`<base href="/grafana/">`))
		// 根相对链接加前缀；跳过 // 协议相对与已带 /grafana/ 前缀者
		for _, attr := range []string{`href="`, `src="`} {
			out = bytes.ReplaceAll(out, []byte(attr+`/`), []byte(attr+`/grafana/`))
			out = bytes.ReplaceAll(out, []byte(attr+`/grafana//`), []byte(attr+`//`))
			out = bytes.ReplaceAll(out, []byte(attr+`/grafana/grafana/`), []byte(attr+`/grafana/`))
		}
		// 前端 JS 路由/接口前缀读 bootData 的 appSubUrl（上游为空），不改则登录后
		// 回跳与 XHR 仍指根路径。仅替换空值形态，避免误伤已有子路径配置。
		out = bytes.ReplaceAll(out, []byte(`"appSubUrl":""`), []byte(`"appSubUrl":"/grafana"`))
		resp.Body = io.NopCloser(bytes.NewReader(out))
		resp.ContentLength = int64(len(out))
		resp.Header.Set("Content-Length", strconv.Itoa(len(out)))
		resp.Header.Del("Content-Encoding")
		return nil
	}
	prevModify := proxy.ModifyResponse
	proxy.ModifyResponse = func(resp *http.Response) error {
		if err := prevModify(resp); err != nil {
			return err
		}
		return rewriteHTML(resp)
	}
	handler := func(c *gin.Context) {
		if _, ok := c.Get("user_id"); !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		// 裸 /grafana 补尾斜杠：Grafana 子路径部署以 /grafana/ 为根
		if c.Request.URL.Path == "/grafana" {
			c.Redirect(http.StatusMovedPermanently, "/grafana/")
			c.Abort()
			return
		}
		proxy.ServeHTTP(c.Writer, c.Request)
	}
	engine.Any("/grafana", handler)
	engine.Any("/grafana/*path", handler)
	logger.Info("Grafana 反代已注册", zap.String("prefix", "/grafana"), zap.String("target", raw))
}
