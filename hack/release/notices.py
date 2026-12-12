# Copyright 2026 The MatrSpace Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

"""生成离线包的第三方声明（公开前审计 LIC-2、LIC-3、LIC-5，决定 R-8）。只用标准库，用 python3 -I 运行。

  notices.py go <输出> <二进制...>        编进 MatrSpace 二进制的 Go 模块：许可与 NOTICE 全文
  notices.py console <输出> <console 目录>  打进控制台的 npm 包：许可全文
  notices.py images <输出> <镜像 tar...>   docker save 的镜像里的操作系统软件包清单（Markdown 表）

镜像 tar 是下载来的数据：只按 tar 读取，不解包到磁盘，不执行其中任何内容。
"""

import io
import json
import os
import re
import subprocess
import sys
import tarfile

# 仓库根目录：go.mod 里 replace 的本地路径相对于它。
REPO_ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

LICENSE_RE = re.compile(r"^(licen[cs]e|copying|notice)([._-].*)?$", re.IGNORECASE)


def license_files(directory):
    """目录顶层的许可类文件，按名字排序。"""
    try:
        names = sorted(os.listdir(directory))
    except OSError:
        return []
    return [os.path.join(directory, n) for n in names
            if LICENSE_RE.match(n) and os.path.isfile(os.path.join(directory, n))]


def read_text(path):
    with open(path, "rb") as f:
        return f.read().decode("utf-8", errors="replace").rstrip() + "\n"


def escape_module(path):
    """Go 模块缓存的路径编码：大写字母写成 ! 加小写。"""
    return "".join("!" + c.lower() if c.isupper() else c for c in path)


def cmd_go(out, binaries):
    modcache = subprocess.check_output(["go", "env", "GOMODCACHE"], text=True).strip()
    goroot = subprocess.check_output(["go", "env", "GOROOT"], text=True).strip()
    mods = {}
    local = {}  # (模块, 版本) → 替换成的本地目录（相对仓库根目录，go.mod 里的写法）
    for b in binaries:
        info = subprocess.check_output(["go", "version", "-m", b], text=True)
        last = None
        for line in info.splitlines():
            parts = line.strip().split()
            if not parts:
                continue
            if parts[0] == "dep" and len(parts) >= 3:
                last = (parts[1], parts[2])
                mods[last] = mods.get(last, set()) | {os.path.basename(b)}
            elif parts[0] == "=>" and last is not None:
                # replace：本项目自己的 module（api）跳过；替换成本地目录的第三方模块是 third_party/ 下的
                # 上游补丁版（如 third_party/remotedialer），许可取自该目录；其余按替换后的模块取许可。
                users = mods.pop(last)
                if len(parts) >= 2 and parts[1].startswith(("./", "../", "/")):
                    if not last[0].startswith("matrspace.com/"):
                        mods[last] = mods.get(last, set()) | users
                        local[last] = parts[1]
                elif len(parts) >= 3:
                    key = (parts[1], parts[2])
                    mods[key] = mods.get(key, set()) | users
                last = None
    missing = []
    with open(out, "w", encoding="utf-8") as w:
        w.write("MatrSpace 自有二进制（matrctl、matr-apiserver、matr-controller-manager、matr-agent）编入的第三方 Go 模块\n")
        w.write("的许可与 NOTICE 全文。由 hack/release/notices.py 从 `go version -m` 与模块缓存生成。\n\n")
        w.write("=" * 78 + "\nGo 工具链与标准库（%s）\n" % subprocess.check_output(["go", "env", "GOVERSION"], text=True).strip())
        # 发布流程传入钉住的上游许可（hack/release/upstream.sha256），没有时取本机工具链的。
        w.write("=" * 78 + "\n" + read_text(os.environ.get("MATR_GO_LICENSE") or os.path.join(goroot, "LICENSE")) + "\n")
        for (path, version) in sorted(mods):
            if path.startswith("matrspace.com/"):
                continue
            d = os.path.join(modcache, escape_module(path) + "@" + version)
            label = version
            if (path, version) in local:
                d = os.path.join(REPO_ROOT, local[(path, version)])
                label = "%s，MatrSpace 补丁版，源码在 %s" % (version, os.path.normpath(local[(path, version)]))
            files = license_files(d)
            w.write("=" * 78 + "\n%s %s（用于：%s）\n" % (path, label, "、".join(sorted(mods[(path, version)]))))
            w.write("=" * 78 + "\n")
            if not files:
                missing.append("%s@%s" % (path, version))
                w.write("（%s 的顶层没有许可文件）\n\n" % d)
                continue
            for f in files:
                w.write("--- %s ---\n%s\n" % (os.path.basename(f), read_text(f)))
    print("Go 模块 %d 个，写入 %s" % (len([m for m in mods if not m[0].startswith("matrspace.com/")]), out))
    if missing:
        print("没有找到许可文件的模块：" + ", ".join(missing), file=sys.stderr)
        sys.exit(1)


def pnpm_licenses(console, prod):
    # @matrspace/shell... 选中外壳与它依赖的工作区包（ui、sdk），它们的依赖（Radix 等）同样打进产物。
    args = ["pnpm", "--dir", console, "--filter", "@matrspace/shell...", "licenses", "list", "--json"]
    if prod:
        args.insert(-1, "--prod")
    data = json.loads(subprocess.check_output(args, text=True))
    pkgs = []
    for lic, items in data.items():
        for it in items:
            for i, version in enumerate(it.get("versions", [])):
                paths = it.get("paths", [])
                pkgs.append({"name": it["name"], "version": version, "license": lic,
                             "path": paths[i] if i < len(paths) else (paths[0] if paths else "")})
    return pkgs


def cmd_console(out, console):
    pkgs = {(p["name"], p["version"]): p for p in pnpm_licenses(console, True)}
    # 构建时打进产物的开发依赖：Module Federation 的运行时、Tailwind 的 preflight 样式。
    for p in pnpm_licenses(console, False):
        if p["name"].startswith("@module-federation/") or p["name"] == "tailwindcss":
            pkgs[(p["name"], p["version"])] = p
    missing = []
    with open(out, "w", encoding="utf-8") as w:
        w.write("MatrSpace 控制台的构建产物里包含的第三方 npm 包的许可全文。由 hack/release/notices.py 从\n")
        w.write("`pnpm licenses list` 与 node_modules 生成；本项目自己的 @matrspace/* 包不在其中。\n\n")
        for key in sorted(pkgs):
            p = pkgs[key]
            if p["name"].startswith("@matrspace/"):
                continue
            w.write("=" * 78 + "\n%s %s（%s）\n" % (p["name"], p["version"], p["license"]) + "=" * 78 + "\n")
            files = license_files(p["path"])
            if not files:
                missing.append("%s@%s" % key)
                w.write("（包里没有许可文件；package.json 声明的许可：%s）\n\n" % p["license"])
                continue
            for f in files:
                w.write("--- %s ---\n%s\n" % (os.path.basename(f), read_text(f)))
    print("npm 包 %d 个，写入 %s" % (len([k for k in pkgs if not k[0].startswith("@matrspace/")]), out))
    if missing:
        print("包里没有许可文件（按 package.json 的声明记录）：" + ", ".join(missing), file=sys.stderr)


def parse_dpkg(text):
    """解析 dpkg 状态文件的段落，返回 [(包, 版本, 源码包)]。"""
    rows = []
    for para in text.split("\n\n"):
        f = {}
        for line in para.splitlines():
            if line[:1] in (" ", "\t") or ":" not in line:
                continue
            k, v = line.split(":", 1)
            f[k.strip()] = v.strip()
        if "Package" in f and "Version" in f:
            if "Status" in f and "installed" not in f["Status"].split():
                continue
            src = f.get("Source", f["Package"]).split()[0]
            rows.append((f["Package"], f["Version"], src))
    return rows


def scan_image_tar(path):
    """返回 {镜像引用: {"os": 系统, "pkgs": [(包, 版本, 源码包)]}}。"""
    outer = tarfile.open(path, "r:")
    members = {m.name: m for m in outer.getmembers() if m.isfile()}

    def blob(name):
        return outer.extractfile(members[name]).read()

    manifest = json.loads(blob("manifest.json"))
    result = {}
    layer_cache = {}
    for img in manifest:
        ref = (img.get("RepoTags") or ["<无标签>"])[0]
        os_name, pkgs = "", {}
        for layer in img["Layers"]:
            if layer not in layer_cache:
                found = {"os": "", "status": [], "statusd": []}
                try:
                    with tarfile.open(fileobj=io.BytesIO(blob(layer)), mode="r:*") as lt:
                        for m in lt:
                            n = m.name.lstrip("./")
                            if not m.isfile():
                                continue
                            if n in ("usr/lib/os-release", "etc/os-release"):
                                t = lt.extractfile(m).read().decode("utf-8", "replace")
                                mm = re.search(r'^PRETTY_NAME="?([^"\n]*)"?', t, re.M)
                                found["os"] = mm.group(1) if mm else ""
                            elif n == "var/lib/dpkg/status":
                                found["status"].append(lt.extractfile(m).read().decode("utf-8", "replace"))
                            elif n.startswith("var/lib/dpkg/status.d/") and not n.endswith((".md5sums", ".list")):
                                found["statusd"].append(lt.extractfile(m).read().decode("utf-8", "replace"))
                except (tarfile.TarError, OSError, EOFError) as e:
                    found["error"] = str(e)
                layer_cache[layer] = found
            f = layer_cache[layer]
            if f["os"]:
                os_name = f["os"]
            if f["status"]:
                pkgs = {}  # 后面的层覆盖前面的完整状态文件
                for t in f["status"]:
                    for r in parse_dpkg(t):
                        pkgs[r[0]] = r
            for t in f["statusd"]:
                for r in parse_dpkg(t):
                    pkgs[r[0]] = r
        result[ref] = {"os": os_name, "pkgs": sorted(pkgs.values())}
    return result


def cmd_images(out, tars):
    with open(out, "w", encoding="utf-8") as w:
        for t in tars:
            for ref, info in sorted(scan_image_tar(t).items()):
                w.write("### `%s`\n\n" % ref)
                w.write("基础系统：%s。\n\n" % (info["os"] or "（没有 os-release）"))
                if not info["pkgs"]:
                    w.write("没有 dpkg 软件包记录。\n\n")
                    continue
                w.write("| 软件包 | 版本 | 源码包 |\n|---|---|---|\n")
                for p, v, s in info["pkgs"]:
                    w.write("| %s | %s | %s |\n" % (p, v, s))
                w.write("\n")
    print("镜像软件包清单写入 %s" % out)


def main():
    if len(sys.argv) < 4 or sys.argv[1] not in ("go", "console", "images"):
        print(__doc__, file=sys.stderr)
        sys.exit(2)
    {"go": lambda: cmd_go(sys.argv[2], sys.argv[3:]),
     "console": lambda: cmd_console(sys.argv[2], sys.argv[3]),
     "images": lambda: cmd_images(sys.argv[2], sys.argv[3:])}[sys.argv[1]]()


if __name__ == "__main__":
    main()
