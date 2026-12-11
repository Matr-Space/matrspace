#!/usr/bin/env bash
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

# 构建项目官网：把 website/ 复制到输出目录，替换占位符，再检查输出。
#
# 用法：hack/build-website.sh <输出目录> <版本> [发布地址]
#
#   <版本>       替换 @@VERSION@@，例如 v0.3.0-alpha.1；只允许字母、数字与 . _ + -
#   [发布地址]   替换 @@RELEASE_URL@@；缺省 https://github.com/Matr-Space/matrspace/releases/tag/<版本>
#   @@DATE@@     取环境变量 MATR_SITE_DATE（YYYY-MM-DD）；没有就取 SOURCE_DATE_EPOCH（UTC）；都没有取当天（UTC）
#
# 替换之后检查两项，失败就报错退出（输出目录留着，便于排查）：
#   1. 输出里不再有 @@；
#   2. 所有 HTML 的 href、src 与 CSS 的 url()、@import：
#      - 站内引用必须是相对路径，指向输出目录里存在的文件；不能以 / 开头，也不能以 / 结尾
#        （直接用 file:// 打开时不会自动取 index.html）；带 #片段的，目标页里要有这个 id；
#      - 资源（src、<link> 的 href、CSS 的 url()）不能来自外部，data: 除外：官网要断网可用；
#      - <a> 指向外部的 http、https、mailto 链接不检查。
#
# 输出目录不存在时创建；已存在时须为空，或者是本脚本以前的输出（含 index.html 与 assets/site.css），
# 后者先清空。website/README.md 是站点的开发说明，不复制。
#
# 依赖 perl（macOS 与常见 Linux 自带）。兼容 macOS 自带的 bash 3.2 与 BSD 工具。

set -o errexit
set -o nounset
set -o pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
SRC_DIR="${ROOT_DIR}/website"

die() {
  echo "错误：$*" >&2
  exit 1
}

usage() {
  echo "用法：hack/build-website.sh <输出目录> <版本> [发布地址]" >&2
  exit 2
}

if [ "$#" -lt 2 ] || [ "$#" -gt 3 ]; then
  usage
fi

OUT_ARG="$1"
VERSION="$2"
RELEASE_URL="${3:-https://github.com/Matr-Space/matrspace/releases/tag/${VERSION}}"

[ -d "${SRC_DIR}" ] || die "找不到站点源文件目录 ${SRC_DIR}"
command -v perl >/dev/null 2>&1 || die "需要 perl"

# 参数检查：替换值里不能再带 @@，也不能带会破坏 HTML 属性的字符。
case "${VERSION}" in
  '' | *[!A-Za-z0-9._+-]*) die "版本只能由字母、数字与 . _ + - 组成：${VERSION}" ;;
esac
case "${RELEASE_URL}" in
  http://* | https://*) ;;
  *) die "发布地址要以 http:// 或 https:// 开头：${RELEASE_URL}" ;;
esac
case "${RELEASE_URL}" in
  *@@* | *'"'* | *"'"* | *'<'* | *'>'* | *' '*) die "发布地址里有不允许的字符：${RELEASE_URL}" ;;
esac

if [ -n "${MATR_SITE_DATE:-}" ]; then
  # 显式给出的发布日期（发布流程用提交者所在时区的日期，免得 UTC 换算差一天）。
  case "${MATR_SITE_DATE}" in
    [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]) BUILD_DATE="${MATR_SITE_DATE}" ;;
    *) die "MATR_SITE_DATE 必须形如 YYYY-MM-DD：${MATR_SITE_DATE}" ;;
  esac
elif [ -n "${SOURCE_DATE_EPOCH:-}" ]; then
  case "${SOURCE_DATE_EPOCH}" in
    *[!0-9]*) die "SOURCE_DATE_EPOCH 不是非负整数：${SOURCE_DATE_EPOCH}" ;;
  esac
  BUILD_DATE="$(perl -MPOSIX=strftime -e 'print strftime("%Y-%m-%d", gmtime($ARGV[0]))' "${SOURCE_DATE_EPOCH}")"
else
  BUILD_DATE="$(date -u +%Y-%m-%d)"
fi

# 输出目录。先按最近的已存在的上级目录检查，不在 website/ 里留下新建的空目录。
if [ -e "${OUT_ARG}" ] && [ ! -d "${OUT_ARG}" ]; then
  die "输出路径已存在且不是目录：${OUT_ARG}"
fi
probe="${OUT_ARG}"
while [ ! -d "${probe}" ]; do
  probe="$(dirname "${probe}")"
done
case "$(cd "${probe}" && pwd -P)/" in
  "${SRC_DIR}/"*) die "输出目录不能在 website/ 里：${OUT_ARG}" ;;
esac
mkdir -p "${OUT_ARG}"
OUT_DIR="$(cd "${OUT_ARG}" && pwd -P)"

case "${OUT_DIR}/" in
  "${SRC_DIR}/"*) die "输出目录不能在 website/ 里：${OUT_DIR}" ;;
esac
case "${ROOT_DIR}/" in
  "${OUT_DIR}/"*) die "输出目录不能是仓库根目录或它的上级：${OUT_DIR}" ;;
esac

if [ -n "$(ls -A "${OUT_DIR}")" ]; then
  if [ -f "${OUT_DIR}/index.html" ] && [ -f "${OUT_DIR}/assets/site.css" ]; then
    echo "清空以前的输出：${OUT_DIR}"
    find "${OUT_DIR}" -mindepth 1 -delete
  else
    die "输出目录非空，也不像本脚本以前的输出：${OUT_DIR}"
  fi
fi

# 复制。
cp -R "${SRC_DIR}/." "${OUT_DIR}/"
rm -f "${OUT_DIR}/README.md"
find "${OUT_DIR}" -name .DS_Store -type f -delete

# 替换占位符。@@RELEASE_URL@@ 先替换：它的值不含 @@（上面已检查）。
find "${OUT_DIR}" -type f \( -name '*.html' -o -name '*.css' -o -name '*.js' -o -name '*.txt' \
  -o -name '*.svg' -o -name '*.xml' -o -name '*.json' \) -print0 |
  MATR_SITE_VERSION="${VERSION}" MATR_SITE_DATE="${BUILD_DATE}" MATR_SITE_RELEASE_URL="${RELEASE_URL}" \
    xargs -0 perl -pi -e '
      s/\@\@RELEASE_URL\@\@/$ENV{MATR_SITE_RELEASE_URL}/g;
      s/\@\@VERSION\@\@/$ENV{MATR_SITE_VERSION}/g;
      s/\@\@DATE\@\@/$ENV{MATR_SITE_DATE}/g;
    '

# 检查 1：不再有 @@。
if grep -rn -- '@@' "${OUT_DIR}" >&2; then
  die "替换后输出里仍有 @@（见上），检查占位符的拼写"
fi

# 检查 2：站内链接与外部资源。
perl - "${OUT_DIR}" <<'PERL'
use strict;
use warnings;
use Cwd qw(realpath);
use File::Basename qw(dirname);
use File::Find qw(find);

my $root = realpath($ARGV[0]);
my (@html, @css);
find(
  {
    no_chdir => 1,
    wanted   => sub {
      return unless -f $_;
      push @html, $_ if /\.html\z/;
      push @css,  $_ if /\.css\z/;
    },
  },
  $root
);

my $errors = 0;
my $refs   = 0;
my %ids_cache;

sub rel {
  my ($p) = @_;
  $p =~ s{^\Q$root\E/?}{};
  return $p;
}

sub report {
  my ($file, $msg) = @_;
  print STDERR rel($file) . "：$msg\n";
  $errors++;
}

sub slurp {
  my ($file) = @_;
  open(my $fh, '<:raw', $file) or die "无法读取 $file：$!\n";
  local $/;
  my $s = <$fh>;
  close($fh);
  return $s;
}

sub ids_of {
  my ($file) = @_;
  return $ids_cache{$file} if $ids_cache{$file};
  my %ids;
  my $s = slurp($file);
  while ($s =~ /\sid\s*=\s*(?:"([^"]*)"|'([^']*)')/g) {
    $ids{ defined $1 ? $1 : $2 } = 1;
  }
  return $ids_cache{$file} = \%ids;
}

sub decode_entities {
  my ($s) = @_;
  $s =~ s/&quot;/"/g;
  $s =~ s/&#39;/'/g;
  $s =~ s/&lt;/</g;
  $s =~ s/&gt;/>/g;
  $s =~ s/&amp;/&/g;
  return $s;
}

# kind：link（可以指向外部页面）或 resource（必须是站内文件或 data:）。
sub check_ref {
  my ($file, $ref, $kind) = @_;
  $ref =~ s/^\s+|\s+$//g;
  return if $ref eq '';
  $refs++;
  if ($ref =~ m{^//}) {
    report($file, "协议相对地址：$ref");
    return;
  }
  if ($ref =~ /^([A-Za-z][A-Za-z0-9+.-]*):/) {
    my $scheme = lc $1;
    return if $scheme eq 'data';
    if ($kind eq 'resource') {
      report($file, "引用了外部资源（官网要断网可用）：$ref");
      return;
    }
    return if $scheme eq 'http' || $scheme eq 'https' || $scheme eq 'mailto';
    report($file, "不允许的链接：$ref");
    return;
  }
  if ($ref =~ m{^/}) {
    report($file, "站内链接要用相对路径：$ref");
    return;
  }
  my ($path, $frag) = $ref =~ /^([^#?]*)(?:\?[^#]*)?(?:#(.*))?\z/s;
  $frag = '' unless defined $frag;
  my $target;
  if ($path eq '') {
    $target = $file;
  } else {
    if ($path =~ m{/\z}) {
      report($file, "链接以 / 结尾，用 file:// 打开时不会取 index.html，请写明文件名：$ref");
      return;
    }
    $path =~ s/%([0-9A-Fa-f]{2})/chr(hex($1))/ge;
    my $candidate = dirname($file) . '/' . $path;
    unless (-e $candidate) {
      report($file, "指向的文件不存在：$ref");
      return;
    }
    $target = realpath($candidate);
    if (index($target . '/', $root . '/') != 0) {
      report($file, "指向输出目录之外：$ref");
      return;
    }
    if (-d $target) {
      report($file, "指向目录，请写明文件名：$ref");
      return;
    }
  }
  if ($frag ne '' && $target =~ /\.html\z/) {
    report($file, "目标页里没有 id=\"$frag\"：$ref") unless ids_of($target)->{$frag};
  }
}

for my $file (sort @html) {
  my $s = slurp($file);
  $s =~ s/<!--.*?-->//gs;
  while ($s =~ /<([A-Za-z][A-Za-z0-9-]*)(\s[^>]*)?>/g) {
    my ($tag, $attrs) = (lc $1, defined $2 ? $2 : '');
    while ($attrs =~ /(?:^|\s)(href|src|xlink:href)\s*=\s*(?:"([^"]*)"|'([^']*)')/gi) {
      my $attr = lc $1;
      my $val  = decode_entities(defined $2 ? $2 : $3);
      my $kind = ($attr eq 'src' || $tag eq 'link') ? 'resource' : 'link';
      check_ref($file, $val, $kind);
    }
  }
  # 内联样式里的 url()
  while ($s =~ /url\(\s*(['"]?)([^'")]+)\1\s*\)/g) {
    my $val = decode_entities($2);
    check_ref($file, $val, $val =~ /^#/ ? q(link) : q(resource));
  }
}

for my $file (sort @css) {
  my $s = slurp($file);
  $s =~ s{/\*.*?\*/}{}gs;
  while ($s =~ /url\(\s*(['"]?)([^'")]+)\1\s*\)/g) {
    check_ref($file, $2, 'resource');
  }
  while ($s =~ /\@import\s+(['"])([^'"]+)\1/g) {
    check_ref($file, $2, 'resource');
  }
}

if ($errors) {
  print STDERR "站内链接检查失败：$errors 处问题（共检查 " . scalar(@html) . " 个页面、$refs 处引用）。\n";
  exit 1;
}
print "站内链接检查通过：" . scalar(@html) . " 个页面、" . scalar(@css) . " 个样式表、$refs 处引用。\n";
PERL

if [ ! -f "${OUT_DIR}/releases/${VERSION}.html" ]; then
  echo "警告：没有这个版本的发行说明 releases/${VERSION}.html；导航里的发行说明链接仍指向原来的页面" >&2
fi

echo "官网已构建到 ${OUT_DIR}（版本 ${VERSION}，日期 ${BUILD_DATE}，发布地址 ${RELEASE_URL}）"
