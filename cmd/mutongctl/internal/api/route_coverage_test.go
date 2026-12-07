package api_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// C 层护栏：服务端 /api/v1/* 路由必须被 CLI 覆盖或显式豁免。
// 新增服务端接口而未补 CLI 命令（或豁免理由）时本测试红。
// 豁免表与理由见 local://mutongctl-spec.md「C 层豁免表」。

// exemptRoutes：不做 CLI 命令的路由及理由。
var exemptRoutes = map[string]string{
	"/api/v1/alerts/webhook":            "机器对机器 webhook 接收端，非 CLI 场景",
	"/api/v1/alerts/external/:source":   "外部告警源 webhook 接收端，非 CLI 场景",
	"/api/v1/users":                     "桩端点：固定返回 ID=1（user_controller.go），无真实列表语义",
	"/api/v1/roles":                     "桩端点：固定返回 ID=1（role_controller.go），无真实列表语义",
	"/api/v1/diagnosis/result/:id":      "桩端点：固定提示文案（diagnosis_controller.go:241），结果在 run 响应内联",
	"/api/v1/diagnosis/chat/:sessionId": "closeChat 与 DELETE /chat/sessions/:id 语义重叠，CLI 用后者",
	"/api/v1/metrics/pod":               "旧版按 kind 分路端点，Web UI 专用（view/src/utils/api.js:56-70）；CLI 统一走 /monitoring/metrics/:resourceType",
	"/api/v1/metrics/node":              "同上，旧版 UI 专用端点",
	"/api/v1/metrics/deployment":        "同上，旧版 UI 专用端点",
	"/api/v1/metrics/statefulset":       "同上，旧版 UI 专用端点",
	"/api/v1/metrics/daemonset":         "同上，旧版 UI 专用端点",
	"/api/v1/metrics/service":           "同上，旧版 UI 专用端点",
	"/api/v1/k8s/resources/:name":       "catch-all 实时资源查询（GetAll），CLI 统一走 graph/nodes 图查询；前缀匹配会误判覆盖，显式豁免",
}

// serverRoutes 解析 controllers/*.go 的 RegisterRoutes，提取 /api/v1 路由。
// Group 前缀 + 相对路径拼接；仅统计 GET/POST/PUT/DELETE/PATCH。
func serverRoutes(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir("../../../../controllers")
	if err != nil {
		t.Fatalf("read controllers dir: %v", err)
	}
	var routes []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join("../../../../controllers", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		// 收集每个函数内的 group 变量→前缀映射
		ast.Inspect(f, func(n ast.Node) bool {
			fn, ok := n.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				return true
			}
			groups := map[string]string{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					// x := receiver.Group("/path")：前缀 = receiver 已登记前缀 + 字面量，
					// 支持嵌套 group（如 chat := api.Group("/chat")，父链递归）。
					if len(x.Lhs) == 1 && len(x.Rhs) == 1 {
						if call, ok := x.Rhs[0].(*ast.CallExpr); ok {
							if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Group" && len(call.Args) == 1 {
								if lit, ok := call.Args[0].(*ast.BasicLit); ok {
									if id, ok := x.Lhs[0].(*ast.Ident); ok {
										parent := ""
										if rid, ok := sel.X.(*ast.Ident); ok {
											parent = groups[rid.Name]
										}
										groups[id.Name] = parent + strings.Trim(lit.Value, `"`)
									}
								}
							}
						}
					}
				case *ast.CallExpr:
					sel, ok := x.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					switch sel.Sel.Name {
					case "GET", "POST", "PUT", "DELETE", "PATCH":
					default:
						return true
					}
					if len(x.Args) < 1 {
						return true
					}
					lit, ok := x.Args[0].(*ast.BasicLit)
					if !ok {
						return true
					}
					path := strings.Trim(lit.Value, `"`)
					prefix := ""
					if id, ok := sel.X.(*ast.Ident); ok {
						prefix = groups[id.Name]
					}
					full := prefix + path
					if strings.HasPrefix(full, "/api/v1") {
						routes = append(routes, sel.Sel.Name+" "+full)
					}
				}
				return true
			})
			return false
		})
	}
	sort.Strings(routes)
	return routes
}

// cliPaths 收集 cmd/mutongctl 下所有 Go 文件中的 /api/ 路径字面量。
func cliPaths(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	paths := map[string]bool{}
	root := "../.."
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "internal" && strings.Contains(p, "mutongctl") {
				// internal 也要扫（api 封装在这里）
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			v := strings.Trim(lit.Value, `"`)
			if strings.HasPrefix(v, "/api/") {
				paths[v] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk cli: %v", err)
	}
	return paths
}

// covered 判断服务端路由是否被 CLI 路径集合覆盖：
// 精确匹配、前缀匹配（CLI 拼 /api/v1/alerts/ + fp）、或参数段通配。
func covered(route string, cli map[string]bool) bool {
	path := strings.SplitN(route, " ", 2)[1]
	if cli[path] {
		return true
	}
	// 去掉参数段后的前缀：/api/v1/alerts/:fingerprint → /api/v1/alerts/
	base := path
	if i := strings.Index(base, ":"); i >= 0 {
		base = base[:i]
	}
	for p := range cli {
		if strings.HasPrefix(p, base) || strings.HasPrefix(path, strings.TrimSuffix(p, "/")) {
			return true
		}
		// CLI 路径含参数拼接（如 /api/v1/inspection/reports/）匹配服务端 /reports/:id
		if strings.HasPrefix(base, p) {
			return true
		}
	}
	return false
}
func TestRouteCoverage(t *testing.T) {
	routes := serverRoutes(t)
	cli := cliPaths(t)
	if len(routes) == 0 {
		t.Fatal("no server routes parsed — parser broken")
	}
	var uncovered []string
	for _, r := range routes {
		path := strings.SplitN(r, " ", 2)[1]
		if _, exempt := exemptRoutes[path]; exempt {
			continue
		}
		if !covered(r, cli) {
			uncovered = append(uncovered, r)
		}
	}
	if len(uncovered) > 0 {
		t.Errorf("服务端路由未被 CLI 覆盖且无豁免（补命令或在 exemptRoutes 写明理由）:\n%s", strings.Join(uncovered, "\n"))
	}
}

// 嵌套 group（chat := api.Group("/chat")）必须被完整枚举，
// 否则护栏会静默漏掉 chat 组下未来新增的路由。
func TestServerRoutesIncludesNestedChatGroup(t *testing.T) {
	routes := serverRoutes(t)
	want := []string{
		"GET /api/v1/diagnosis/chat/sessions",
		"GET /api/v1/diagnosis/chat/sessions/:id",
		"DELETE /api/v1/diagnosis/chat/sessions/:id",
	}
	set := map[string]bool{}
	for _, r := range routes {
		set[r] = true
	}
	for _, w := range want {
		if !set[w] {
			t.Errorf("nested group route not enumerated: %s", w)
		}
	}
}
