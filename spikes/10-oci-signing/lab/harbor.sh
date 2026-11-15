#!/bin/bash
# 在验证服务器上用官方 online installer（v2.15.5，sha256 已按 GitHub 发布页核对）起一个 Harbor。
# 不用 install.sh：先跑 prepare 生成 docker-compose.yml，再改三处以符合验证环境的规矩：
#   - 容器名加 v10-harbor- 前缀，compose 项目名 v10-harbor（网络 v10-harbor_harbor）；
#   - 日志容器的 1514 改为 21014；入口 21080 只绑 docker 网桥网关地址；
#   - 不装 trivy。
# 生成的配置有只给 root 读的文件（与官方 install.sh 一样以 root 运行 compose）。
# 用法：WORK=~/validations/v10 harbor.sh up|down
set -euo pipefail
WORK=${WORK:-$HOME/validations/v10}
H=$WORK/harbor
GW=$(docker network inspect bridge -f '{{range .IPAM.Config}}{{.Gateway}}{{end}}')
COMPOSE="sudo $WORK/bin/docker-compose -p v10-harbor -f $H/docker-compose.yml"

case "${1:-up}" in
down)
  [ -f "$H/docker-compose.yml" ] && $COMPOSE down -v || true
  sudo rm -rf "$WORK/harbor-data" "$WORK/harbor-log" "$H"
  exit 0;;
esac

rm -rf "$H"; mkdir -p "$H"
cp -a "$WORK/dl/harbor/harbor/." "$H/"
umask 077
[ -f "$WORK/harbor-admin-password" ] || head -c 18 /dev/urandom | base64 | tr -d '/+=' > "$WORK/harbor-admin-password"
[ -f "$WORK/harbor-db-password" ] || head -c 18 /dev/urandom | base64 | tr -d '/+=' > "$WORK/harbor-db-password"
umask 022
ADMIN=$(cat "$WORK/harbor-admin-password"); DB=$(cat "$WORK/harbor-db-password")
sed -e "s|^hostname: .*|hostname: $GW|" \
    -e "0,/^  port: 80$/s//  port: 21080/" \
    -e '/^https:/,/private_key:/ s/^/#/' \
    -e "s|^harbor_admin_password: .*|harbor_admin_password: $ADMIN|" \
    -e "s|^  password: root123|  password: $DB|" \
    -e "s|^data_volume: .*|data_volume: $WORK/harbor-data|" \
    -e "s|^    location: /var/log/harbor|    location: $WORK/harbor-log|" \
    "$H/harbor.yml.tmpl" > "$H/harbor.yml"
mkdir -p "$WORK/harbor-data" "$WORK/harbor-log"
# prepare 的临时容器也按规矩命名
sed -i 's|docker run --rm -v \$input_dir|docker run --rm --name v10-harbor-prepare -v $input_dir|' "$H/prepare"
(cd "$H" && ./prepare)
sudo chown "$(id -u):$(id -g)" "$H/docker-compose.yml"   # prepare 以 root 写出
python3 - "$H/docker-compose.yml" "$GW" <<'PY'
import re, sys
p, gw = sys.argv[1], sys.argv[2]
s = open(p).read()
s = re.sub(r'container_name: (\S+)', r'container_name: v10-harbor-\1', s)
s = s.replace('127.0.0.1:1514:10514', '127.0.0.1:21014:10514')
s = s.replace('tcp://localhost:1514', 'tcp://localhost:21014')
s = re.sub(r'- (\d+:)?21080:8080', '- %s:21080:8080' % gw, s)
open(p, 'w').write(s)
PY
grep -nE 'container_name|21014|21080' "$H/docker-compose.yml"
$COMPOSE up -d
for i in $(seq 1 90); do
  st=$(curl -s "http://$GW:21080/api/v2.0/health" | python3 -c 'import sys,json;print(json.load(sys.stdin)["status"])' 2>/dev/null || true)
  [ "$st" = healthy ] && break
  sleep 5
done
echo "harbor health: $st"
for p in direct ext repl; do
  curl -s -o /dev/null -w "project $p: %{http_code}\n" -u "admin:$ADMIN" -H 'Content-Type: application/json' \
    -X POST "http://$GW:21080/api/v2.0/projects" -d "{\"project_name\":\"$p\",\"public\":false}"
done
# 复制要能连到 zot 与 distribution；断网验签要能连到 Harbor 的入口
for c in v10-zot v10-zot21 v10-dist v10-reg2; do docker network connect v10-harbor_harbor $c 2>/dev/null || true; done
docker network connect v10-offline v10-harbor-nginx 2>/dev/null || true
echo "harbor at $GW:21080"
