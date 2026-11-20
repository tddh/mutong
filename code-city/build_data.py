#!/usr/bin/env python3
"""重明代码城数据管线：所有数字来自真实 git / 文件系统命令。

产出 city-data.json，供 3D 城与 SVG 引用图共用。
口径：
- 建楼文件：git 跟踪的 Go 非测试源文件 + view/src 下非测试 .js/.html
- 楼高 = 行数（wc -l 口径）；窗户亮度 = 提交次数；炊烟 = fix 提交次数
- fix 口径：git log --follow --pretty=%s -- <file> 中以 fix 开头的提交（conventional commits）
- Go 引用是包级：文件 -> 模块内被 import 的包目录（Go 语法决定，无法精确到文件）
- 前端引用是文件级：import / <script src> 相对路径解析到真实文件
"""
import json
import os
import re
import subprocess
import sys
from collections import defaultdict
from datetime import date

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
MODULE = "gitee.com/tddh/mutong"


def git(*args):
    return subprocess.run(
        ["git", *args], cwd=ROOT, capture_output=True, text=True, check=True
    ).stdout


def tracked(pattern):
    out = git("ls-files", pattern)
    return [l for l in out.splitlines() if l]


def ward_of(path):
    if path.startswith("view/"):
        return "view"
    return path.split("/")[0]


GO_FUNC = re.compile(r"^func\s+(?:\([^)]*\)\s*)?([A-Za-z_]\w*)\s*\(", re.M)
GO_VAR = re.compile(r"^(?:var|const)\s+([A-Za-z_]\w*)", re.M)
JS_FUNC = re.compile(
    r"^\s*(?:export\s+)?(?:async\s+)?function\s+([A-Za-z_]\w*)", re.M)
JS_ARROW = re.compile(
    r"^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_]\w*)\s*=\s*"
    r"(?:async\s*)?(?:\([^)]*\)|[A-Za-z_]\w*)\s*=>", re.M)
JS_CLASS = re.compile(r"^\s*(?:export\s+)?class\s+([A-Za-z_]\w*)", re.M)
JS_FUNEXPR = re.compile(
    r"^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_]\w*)\s*=\s*(?:async\s*)?function",
    re.M)
JS_VAR = re.compile(
    r"^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_]\w*)\s*=", re.M)


def symbols_of(path, src):
    """顶层声明正则解析（非完整 AST）：按所占行数取前 12。"""
    lines = src.count("\n") + 1
    hits = []
    if path.endswith(".go"):
        hits += [(m.start(), m.group(1), "func") for m in GO_FUNC.finditer(src)]
        hits += [(m.start(), m.group(1), "var") for m in GO_VAR.finditer(src)]
    else:
        for rx, kind in ((JS_FUNC, "func"), (JS_ARROW, "func"),
                         (JS_FUNEXPR, "func"), (JS_CLASS, "class"),
                         (JS_VAR, "var")):
            hits += [(m.start(), m.group(1), kind) for m in rx.finditer(src)]
    hits.sort()
    uniq = []
    for h in hits:
        if not uniq or uniq[-1][0] != h[0]:
            uniq.append(h)
    hits = uniq
    out = []
    for i, (pos, name, kind) in enumerate(hits):
        start = src.count("\n", 0, pos) + 1
        end = (src.count("\n", 0, hits[i + 1][0]) + 1) if i + 1 < len(hits) else lines
        out.append({"n": name, "k": kind, "l": max(1, end - start), "s": start})
    if not path.endswith(".go"):
        best = {}
        for s in out:
            if s["n"] not in best or s["l"] > best[s["n"]]["l"]:
                best[s["n"]] = s
        out = list(best.values())
    nf = sum(1 for s in out if s["k"] == "func")
    nv = len(out) - nf
    out.sort(key=lambda s: -s["l"])
    top = out[:12]
    have = {s["n"] for s in top}
    for s in out:  # 附加保底：主要变量/类即使行数小也入列（只增不改前12）
        if s["k"] != "func" and s["n"] not in have and len(top) < 14:
            top.append(s)
            have.add(s["n"])
    return top, nf, nv


WARD_NAMES = {
    "cmd": "命令行坊",
    "controllers": "接口坊",
    "services": "服务坊",
    "models": "模型坊",
    "interfaces": "契约坊",
    "config": "配置坊",
    "pkg": "工具坊",
    "view": "前端坊",
}


def main():
    go_files = [f for f in tracked("*.go") if not f.endswith("_test.go")]
    fe_files = [
        f
        for f in tracked("view/src/*")
        if f.endswith((".js", ".html")) and "__tests__" not in f
    ]
    files = sorted(go_files + fe_files)
    fileset = set(files)

    buildings = []
    blocks = {}
    for path in files:
        full = os.path.join(ROOT, path)
        src = open(full, encoding="utf-8", errors="replace").read()
        loc = src.count("\n") + (1 if src and not src.endswith("\n") else 0)
        syms, nf, nv = symbols_of(path, src)
        subjects = git("log", "--follow", "--pretty=%s", "--", path).splitlines()
        commits = len(subjects)
        fixes = sum(1 for s in subjects if re.match(r"^fix(\(|:|!)", s))
        d = os.path.dirname(path) or "."
        blocks.setdefault(d, {"id": d, "ward": ward_of(path), "count": 0})
        blocks[d]["count"] += 1
        buildings.append(
            {
                "id": path,
                "name": os.path.basename(path),
                "block": d,
                "ward": ward_of(path),
                "lang": "go" if path.endswith(".go") else "fe",
                "loc": loc,
                "commits": commits,
                "fixes": fixes,
                "syms": syms,
                "nf": nf,
                "nv": nv,
            }
        )

    # Go 包级引用
    go_edges = set()
    import_re = re.compile(r'"(' + re.escape(MODULE) + r'/[^"]+)"')
    for b in buildings:
        if b["lang"] != "go":
            continue
        src = open(os.path.join(ROOT, b["id"]), encoding="utf-8").read()
        for imp in import_re.findall(src):
            target = imp[len(MODULE) + 1 :]
            if target in blocks and target != b["block"]:
                go_edges.add((b["id"], target))

    # 前端文件级引用
    fe_edges = set()
    js_re = re.compile(
        r"""(?:\bfrom\s*|\bimport\s*\(\s*|^\s*import\s+)['"]([^'"]+)['"]""",
        re.M,
    )
    script_re = re.compile(r'<script[^>]+src=["\']([^"\']+)["\']')
    for b in buildings:
        if b["lang"] != "go":
            src = open(os.path.join(ROOT, b["id"]), encoding="utf-8").read()
            specs = js_re.findall(src) if b["id"].endswith(".js") else script_re.findall(src)
            for spec in specs:
                if not spec.startswith("."):
                    continue
                target = os.path.normpath(os.path.join(b["block"], spec))
                for cand in (target, target + ".js", target + "/index.js"):
                    if cand in fileset and cand != b["id"]:
                        fe_edges.add((b["id"], cand))
                        break

    # 街区级车流（街道宽度/车次密度用）
    traffic = defaultdict(int)
    for src, dst in go_edges:
        a = os.path.dirname(src)
        if a != dst:
            traffic[(a, dst)] += 1
    for src, dst in fe_edges:
        a, b2 = os.path.dirname(src), os.path.dirname(dst)
        if a != b2:
            traffic[(a, b2)] += 1

    total_commits = int(git("rev-list", "--count", "HEAD"))
    all_subjects = git("log", "--pretty=%s").splitlines()
    total_fix = sum(1 for s in all_subjects if re.match(r"^fix(\(|:|!)", s))

    data = {
        "meta": {
            "project": "重明 (Mutong)",
            "generatedAt": date.today().isoformat(),
            "headCommit": git("rev-parse", "--short", "HEAD").strip(),
            "totalCommits": total_commits,
            "totalFixCommits": total_fix,
            "buildingCount": len(buildings),
            "goBuildingCount": len(go_files),
            "feBuildingCount": len(fe_files),
            "goEdgeCount": len(go_edges),
            "feEdgeCount": len(fe_edges),
            "rules": {
                "loc": "文件实际行数（含空行与注释）",
                "commits": "git log --follow --pretty=%s -- <file> 的提交数",
                "fixes": "上述提交中以 fix 开头（conventional commits）的数量",
                "goRef": "Go import 为包级引用：文件 → 模块内被 import 的包目录",
                "feRef": "前端 import / <script src> 相对路径，解析到真实文件",
                "syms": "正则解析具名 func/var/const/class/箭头函数声明（Go 取顶层，前端含缩进），按名去重、按所占行数取前 12（非完整 AST）",
            },
        },
        "wardNames": WARD_NAMES,
        "blocks": sorted(blocks.values(), key=lambda x: x["id"]),
        "buildings": buildings,
        "goEdges": [{"from": a, "to": b} for a, b in sorted(go_edges)],
        "feEdges": [{"from": a, "to": b} for a, b in sorted(fe_edges)],
        "traffic": [{"from": a, "to": b, "n": n} for (a, b), n in sorted(traffic.items())],
    }
    out = os.path.join(os.path.dirname(os.path.abspath(__file__)), "city-data.json")
    with open(out, "w", encoding="utf-8") as fh:
        json.dump(data, fh, ensure_ascii=False, indent=1)
    m = data["meta"]
    print(
        f"楼 {m['buildingCount']} 栋（Go {m['goBuildingCount']} / 前端 {m['feBuildingCount']}），"
        f"Go 包级引用 {m['goEdgeCount']} 条，前端文件级引用 {m['feEdgeCount']} 条，"
        f"提交 {m['totalCommits']} 次，fix {m['totalFixCommits']} 次 → {out}"
    )


if __name__ == "__main__":
    sys.exit(main())