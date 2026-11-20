#!/usr/bin/env python3
"""重生成 city-data.json 并组装单文件产物（three.js 与数据全部内联，离线可开）。"""
import os
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))


def inline(template, out, replacements):
    html = open(os.path.join(HERE, "src", template), encoding="utf-8").read()
    for marker, path in replacements.items():
        content = open(path, encoding="utf-8").read()
        if "</script" in content.lower():
            content = content.replace("</script", "<\\/script")
        if marker not in html:
            sys.exit(f"模板 {template} 缺少占位符 {marker}")
        html = html.replace(marker, content)
    dst = os.path.join(HERE, out)
    open(dst, "w", encoding="utf-8").write(html)
    print(f"→ {dst}（{os.path.getsize(dst)//1024} KB）")


def main():
    subprocess.run([sys.executable, os.path.join(HERE, "build_data.py")], check=True)
    data = os.path.join(HERE, "city-data.json")
    three = os.path.join(HERE, "vendor", "three.min.js")
    silk = os.path.join(HERE, "src", "silk.js")
    inline("city.html", "mutong-city.html",
           {"@@THREE@@": three, "@@DATA@@": data, "@@SILK@@": silk})
    inline("scroll.html", "mutong-scroll.html",
           {"@@DATA@@": data, "@@SILK@@": silk})
    bridge = os.path.join(HERE, "src", "bridge.html")
    if os.path.exists(bridge):
        inline("bridge.html", "hongqiao.html", {"@@THREE@@": three, "@@SILK@@": silk})
    else:
        print("（src/bridge.html 尚未就绪，跳过虹桥）")


if __name__ == "__main__":
    main()