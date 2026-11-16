# hack/lab：验证服务器上的虚拟机实验室

在验证服务器上用 libvirt 建虚拟机，支撑三件事：

- 总体设计 7.2 的一级系统（Ubuntu 24.04、Rocky 9、Debian 13）在真实发行版上的验证；
- 10.2 的装机矩阵 e2e：在一级系统的虚拟机上、在强制断网的环境里（无默认路由、无外部 DNS）跑安装、扩缩容、升级、恢复；
- 11.1 第 1 项（k0smotron RemoteMachine + kubeadm）的限时验证：同机重置重入、单控制面就地升级等都要在可以随时回到干净状态的主机上反复做。

kind 多集群环境（`make kind-up`）也跑在这台服务器上，与虚拟机共用资源预算（见下文）。

## 文件

| 文件 | 用途 |
|---|---|
| `lab.sh` | 入口，在本机运行。只拼命令：每个子命令都把 `remote.sh` 经 ssh 传到服务器、以 root 执行（`sudo -n bash -s`）；`ssh` 与 `check` 再用取回的地址与主机密钥经服务器跳板登录虚拟机。兼容 macOS 自带的 bash 3.2 |
| `remote.sh` | 服务器端的实现：镜像下载与校验、网络、cloud-init 种子盘、virt-install、快照。三种系统的版本与校验和钉在它的 `os_def` 里 |
| `vm-check.sh` | `lab.sh check` 经 ssh 传进虚拟机执行的检查 |

仓库里不写服务器的地址与用户名，一律从环境变量读取。

## 前置条件

- 服务器：x86_64，`/dev/kvm` 可用（嵌套虚拟化已开），装好 qemu-system-x86、libvirt（`qemu:///system`，monolithic 的 libvirtd 或模块化守护进程都可以）、virt-install、qemu-utils、ovmf、cloud-image-utils（`cloud-localds`）、curl、gpg / gpgv、jq、openssh-client，以及 Ubuntu 的 `ubuntu-cloudimage-keyring`（`/usr/share/keyrings/ubuntu-cloudimage-keyring.gpg`，用来验 Ubuntu 镜像的签名）。登录用户有免密码 sudo。
- 本机：ssh、bash（macOS 自带的即可），不需要安装任何东西，也不改 `~/.ssh/config`。
- 一对专用密钥：私钥能登录服务器；公钥会授权给虚拟机里的用户 `matr`。

## 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `MATR_LAB_SSH` | 无，必填 | 服务器，形如 `user@host` |
| `MATR_LAB_KEY` | `~/.ssh/matrspace-lab_ed25519` | 登录服务器与虚拟机用的私钥 |
| `MATR_LAB_PUBKEY` | `${MATR_LAB_KEY}.pub` | 授权给虚拟机用户 `matr` 的公钥 |
| `MATR_LAB_MAX_RUNNING` | `4` | 同时运行的实验室虚拟机上限，`create`、`start` 超出时拒绝 |
| `MATR_LAB_PKG_MIRROR` | `cn` | `matr-lab` 网络上的虚拟机的软件源：`cn` 用国内镜像站（Ubuntu、Debian 用清华，Rocky 用阿里云），`official` 保持镜像自带的官方源 |
| `MATR_LAB_IMAGE_MIRROR` | `cn` | 下载云镜像时先试国内镜像站，没有该文件或校验和不符时退回官方地址；`official` 只用官方地址。校验和文件与签名始终取自官方地址 |

```sh
export MATR_LAB_SSH=<用户>@<服务器>
export MATR_LAB_KEY=~/.ssh/matrspace-lab_ed25519
```

## 命令

| 命令 | 作用 |
|---|---|
| `lab.sh images [系统...]` | 下载并核对云镜像（默认三种），放到 `/var/lib/libvirt/images/matr-base/`，root 所有、只读。已有且校验和一致的跳过；已有但校验和不符时报错，不覆盖 |
| `lab.sh verify-images` | 重新计算三个基础镜像的校验和，确认没有被改动 |
| `lab.sh net` | 建 `matr-lab` 与 `matr-offline` 两个网络并设为自动启动；可以重复执行 |
| `lab.sh create <名> <系统> [--net nat\|offline] [--cpus N] [--memory MiB] [--disk GiB] [--no-wait]` | 建虚拟机并开机：默认 `nat`、2 vCPU、4096 MiB、40 GiB。等 SSH 就绪（主机密钥与预生成的一致），再经跳板等 cloud-init 完成（`--no-wait` 不等 cloud-init） |
| `lab.sh start <名>...` | 开机，等 SSH 就绪 |
| `lab.sh stop [--force] <名>...` | 正常关机（ACPI），最多等 180 秒；`--force` 到时仍未关机就强制断电 |
| `lab.sh destroy <名>...` | 删除虚拟机：域、全部快照、磁盘、种子盘、DHCP 预留。只删本脚本建的虚拟机，基础镜像不动 |
| `lab.sh list` | 列出实验室虚拟机：系统、网络、状态、规格、地址、快照 |
| `lab.sh snapshot <名> <快照名> [--live]` | 打 libvirt 内部快照（存在虚拟机自己的磁盘与 UEFI 变量存储里）。默认要求已关机，恢复后从开机开始；`--live` 对运行中的虚拟机打带内存状态的快照 |
| `lab.sh restore <名> <快照名> [--start]` | 恢复到快照，运行中的先断电；`--start` 恢复后开机 |
| `lab.sh ssh <名> [命令...]` | 经服务器跳板以 `matr` 登录虚拟机；带命令时在虚拟机上执行（参数按 ssh 的规则拼成一条命令，由虚拟机上的 shell 解释） |
| `lab.sh ip <名>` | 打印虚拟机的地址 |
| `lab.sh known-hosts <名>` | 打印虚拟机的 known_hosts 行（手工 ssh 时用） |
| `lab.sh check <名>...` | 逐项检查：主机名、内核与镜像自带的一致且不低于 5.13、cgroup v2、免密码 sudo、sshd 禁止密码登录、cloud-init 完成；`nat` 的检查外网与软件源，`offline` 的检查断网，并从服务器直接连它的 SSH |

系统名：`ubuntu2404`、`rocky9`、`debian13`。虚拟机名：小写字母开头，只含小写字母、数字与 `-`，2–32 个字符，同时用作主机名。

典型用法：

```sh
hack/lab/lab.sh net
hack/lab/lab.sh images
hack/lab/lab.sh create ubuntu2404-1 ubuntu2404
hack/lab/lab.sh create ubuntu2404-off1 ubuntu2404 --net offline
hack/lab/lab.sh check ubuntu2404-1 ubuntu2404-off1
hack/lab/lab.sh stop ubuntu2404-1 ubuntu2404-off1
hack/lab/lab.sh snapshot ubuntu2404-1 clean
hack/lab/lab.sh restore ubuntu2404-1 clean --start   # 每轮测试前回到干净状态
```

## 系统与镜像

版本与校验和钉在 `remote.sh` 的 `os_def` 里；换版本时同时改那里与下表。

| 系统 | 镜像 | 校验和与签名 | 镜像自带的内核 |
|---|---|---|---|
| `ubuntu2404` | Ubuntu 24.04 LTS（noble）server cloud image amd64，`release-20261017` | `cloud-images.ubuntu.com` 的 `SHA256SUMS`，用服务器自带的 `ubuntu-cloudimage-keyring` 验 `SHA256SUMS.gpg` | `6.8.0-147-generic`（官方 `.manifest`） |
| `rocky9` | Rocky Linux 9.8 GenericCloud Base x86_64，`20260525.0` | `download.rockylinux.org` 的 `.CHECKSUM`，用 RPM-GPG-KEY-Rocky-9 验 `.CHECKSUM.asc`；公钥指纹钉为 `21CB256AE16FC54C6E652949702D426D350D275D` | `5.14.0-687.10.1.el9_8.0.1.x86_64`（镜像里的 kernel 包） |
| `debian13` | Debian 13（trixie）genericcloud amd64，`20261111-2659` | `cloud.debian.org` 的 `SHA512SUMS`（上游不发布签名，只能靠 HTTPS） | `6.12.116+deb13-cloud-amd64`（官方 `.json` 包清单） |

`images` 的步骤：每个镜像下载到自己的新目录；从官方目录取校验和文件（及签名）并验签；核对官方值等于脚本里钉住的值；下载镜像（先镜像站后官方，断线续传）；核对下载文件的校验和；确认是没有后备文件、没有外部数据文件的 qcow2；改为 root 所有、0444 后移到 `matr-base/`，旁边写一份 `<文件>.info` 记录实际下载地址与校验结果。

## 网络

| 网络 | 网段 | 网桥 | 说明 |
|---|---|---|---|
| `matr-lab` | 10.70.1.0/24 | `virbr-matrlab` | libvirt NAT，经服务器上外网。DHCP 与 DNS 由 libvirt 的 dnsmasq 提供，本地域 `lab.internal` |
| `matr-offline` | 10.70.2.0/24 | `virbr-matroff` | libvirt 隔离网络：没有转发、DHCP 不下发网关、不提供 DNS。服务器经 10.70.2.1 访问虚拟机，虚拟机出不去。供离线装机测试 |

- 网段避开服务器所在的局域网 192.168.0.0/16、Docker 与 kind 的 172.17–172.31，以及 `test/e2e/kind` 三个集群的 10.10–10.12、10.110–10.112。
- 每台虚拟机在 .10–.99 里分到一个固定地址（DHCP 预留，按 MAC），重启、恢复快照后不变，供多节点集群使用；.100–.254 是动态池。删掉的虚拟机的租约要 1 小时才到期，期间 dnsmasq 不肯把该地址给新的 MAC，所以 `create` 会跳过仍有租约的地址：刚删掉又重建的同名虚拟机会换一个地址。
- 不动服务器的 `ens160`、默认路由与 libvirt 自带的 `default` 网络（192.168.122.0/24，保持不启用）。
- 服务器上的 Docker 把 iptables `FORWARD` 链的默认策略设为 DROP。libvirt 用 iptables 后端（`network.conf` 未设 `firewall_backend` 时的默认），把自己的 `LIBVIRT_FW*` 链插在 `FORWARD` 最前面，两者共存；`matr-lab` 上的虚拟机能上外网已实测。

## 虚拟机

- 磁盘 `/var/lib/libvirt/images/matr-lab/<名>.qcow2`，以 `matr-base/` 里的基础镜像为后备文件（`qemu-img create -b <基础镜像> -F qcow2`），写入只落在虚拟机自己的文件里；快照也存在这个文件里。基础镜像是否被改动可用 `lab.sh verify-images` 核对。
- libvirt 的 DAC 安全驱动在虚拟机启动时把后备文件的属主改成 `libvirt-qemu:kvm`，停机后不改回（后备文件可能被多台虚拟机共用）。模式仍是 0444，内容不变。
- virt-install 第一次用 `matr-lab/` 目录时自动建了同名的目录型存储池 `matr-lab`，脚本不依赖它。
- cloud-init 用 NoCloud 种子盘 `<名>-seed.iso`（`cloud-localds`），源文件与 `vm.env` 在 `matr-lab/meta/<名>/`（root、0700）：
  - 主机名为虚拟机名；只建用户 `matr`（镜像的默认用户 ubuntu、rocky、debian 不建），免密码 sudo，账户没有密码，只授权 `MATR_LAB_PUBKEY`；
  - `ssh_pwauth: false`，另写 `/etc/ssh/sshd_config.d/00-lab.conf`：`PasswordAuthentication no`、`KbdInteractiveAuthentication no`、`PermitRootLogin no`；
  - SSH 主机密钥（ed25519）由服务器预先生成并写进种子盘，`lab.sh` 据此核对虚拟机的身份；
  - `matr-lab` 上的虚拟机按发行版换软件源：Ubuntu 与 Debian 经 cloud-init 的 `apt` 模块用 `mirrors.tuna.tsinghua.edu.cn`（Ubuntu 写进 `ubuntu.sources`；Debian 的云镜像用 `mirror+file:`，地址写在 `/etc/apt/mirrors/debian.list` 与 `debian-security.list`），Rocky 把 `/etc/yum.repos.d/rocky*.repo` 的 `mirrorlist` 换成 `mirrors.aliyun.com/rockylinux` 的 `baseurl`（原文件留作 `*.repo.orig`）。`matr-offline` 上的保持镜像自带的配置；
  - 不升级软件包（`package_update: false`），内核保持镜像自带的版本。
- 固件是 UEFI（OVMF `OVMF_CODE_4M.fd`，不开安全启动），变量存储是 `/var/lib/libvirt/qemu/nvram/<名>_VARS.qcow2`（`create` 用 `qemu-img convert` 从 `OVMF_VARS_4M.fd` 生成）。不用 SeaBIOS 的原因：这台服务器本身是 VMware 虚拟机，KVM 跑在嵌套虚拟化上，SeaBIOS 下 Rocky 9 与 Debian 13 每次都在 BIOS 阶段执行实模式软中断（`int 19h`、`int 10h`）时报 `KVM: entry failed, hardware error 0x7` 并暂停（Ubuntu 24.04 恰好不触发）；UEFI 下三种系统都正常。变量存储用 qcow2 而不是 raw，是因为 libvirt 只在 pflash 也是 qcow2 时才允许带内存状态的内部快照，而 libvirt 12 不会把 raw 模板转成 qcow2。
- q35、virtio 磁盘与网卡、`host-passthrough` CPU、virtio-rng，串口控制台可用 `virsh console <名>` 查看。不设开机自启。

## 资源预算

| 项 | 预算 |
|---|---|
| 虚拟机规格 | 默认每台 2 vCPU、4 GB 内存、40 GB 磁盘（qcow2 按需增长，实际占用远小于 40 GB） |
| 同时运行 | 最多 4 台（一种系统的一组），其余关机；`create`、`start` 按 `MATR_LAB_MAX_RUNNING` 拦截 |
| kind | 三个集群约 6 GB 内存，与虚拟机同时运行时合计约 22 GB |
| 服务器 | 16 vCPU；约定为 30 GB 内存（实测 `MemTotal` 约 61 GiB）；`/` 约 450 GB 可用 |

## 经服务器跳板登录虚拟机

虚拟机的地址（10.70.x.y）只在服务器上可达，本机经服务器跳板登录：

```sh
hack/lab/lab.sh ssh ubuntu2404-1                  # 交互登录
hack/lab/lab.sh ssh ubuntu2404-1 sudo uname -a    # 执行一条命令
```

`lab.sh ssh` 用临时的 known_hosts（内容是服务器上为这台虚拟机预生成的主机密钥）并开 `StrictHostKeyChecking=yes`，不写 `~/.ssh/known_hosts`；跳板用 `ProxyCommand`（`ssh -W`），因为 `-J` 不会把 `-i` 与 `IdentitiesOnly` 带给跳板连接。

手工连接（例如给别的工具用）时：

```sh
hack/lab/lab.sh known-hosts ubuntu2404-1 > /tmp/lab-ubuntu2404-1.known_hosts
ssh -i ~/.ssh/matrspace-lab_ed25519 -o IdentitiesOnly=yes \
  -o UserKnownHostsFile=/tmp/lab-ubuntu2404-1.known_hosts -o StrictHostKeyChecking=yes \
  -o ProxyCommand="ssh -i ~/.ssh/matrspace-lab_ed25519 -o IdentitiesOnly=yes -W %h:%p $MATR_LAB_SSH" \
  matr@$(hack/lab/lab.sh ip ubuntu2404-1)
```

想长期使用时，可以自己在 `~/.ssh/config` 里为 `10.70.*.*` 配同样的 `ProxyCommand`、`IdentityFile` 与 `IdentitiesOnly`（脚本不会替你改这个文件）。重建同名虚拟机会换主机密钥与地址，届时重新取 known_hosts。

离线虚拟机（`matr-offline`）同样经服务器登录：服务器在 10.70.2.1 上，能直接访问虚拟机，虚拟机访问不到服务器以外的任何地方。

## 快照的约定

- 每台虚拟机建好、`check` 通过后关机，打一个名为 `clean` 的快照；测试前 `restore <名> clean --start` 回到干净状态。
- 快照是 libvirt 内部快照，同时存在虚拟机的磁盘与 UEFI 变量存储两个 qcow2 里（种子盘是只读光驱，不打快照）。
- 关机快照不含内存，恢复后虚拟机处于关机状态，开机后 cloud-init 不会重跑（instance-id 不变），地址不变。
- `--live` 快照带内存状态，恢复后直接处于运行中，但虚拟机的时钟会跳回打快照的时刻。

## 当前的虚拟机（2026-11-15）

| 名称 | 系统 | 网络 | 地址 | 内核 | cgroup | 快照 |
|---|---|---|---|---|---|---|
| `ubuntu2404-1` | Ubuntu 24.04.5 LTS | `matr-lab` | 10.70.1.16 | 6.8.0-147-generic | v2（cgroup2fs，无 v1 层级） | `clean`（关机） |
| `rocky9-1` | Rocky Linux 9.8 | `matr-lab` | 10.70.1.17 | 5.14.0-687.10.1.el9_8.0.1.x86_64 | v2（cgroup2fs，无 v1 层级） | `clean`（关机） |
| `debian13-1` | Debian 13 | `matr-lab` | 10.70.1.18 | 6.12.116+deb13-cloud-amd64 | v2（cgroup2fs，无 v1 层级） | `clean`（关机） |
| `ubuntu2404-off1` | Ubuntu 24.04.5 LTS | `matr-offline` | 10.70.2.11 | 6.8.0-147-generic | v2（cgroup2fs，无 v1 层级） | `clean`（关机） |

四台都是 2 vCPU、4096 MiB、40 GiB，`check` 全部通过；可用控制器都是 `cpuset cpu io memory hugetlb pids rdma misc`。三台 `matr-lab` 的能直连外网、能解析外部域名，`apt-get update` / `dnf makecache` 从国内镜像站成功。`ubuntu2404-off1` 没有默认路由、解析不了外部域名、连不上外网地址，临时加上经 10.70.2.1 的默认路由后仍出不去（服务器不转发）；服务器能直接连它的 SSH。四台都已关机。

## 已知情况

- `lab.sh` 每个子命令都会重新传一次 `remote.sh`（约 40 KB），开销可以忽略。
- 服务器端的命令都以 root 执行（`sudo -n`），所以只给信任的人这台服务器的登录权限。
- cloud-init 的 `ssh_genkeytypes` 不能写空列表（schema 校验不通过，cloud-init 会以 degraded 结束），所以写 `[ed25519]`：这个类型已由 `ssh_keys` 提供，不会重新生成。
- 服务器上的 `ssh-keyscan` 会在标准输出上另打一行以 `#` 开头的版本信息，`remote.sh` 取主机密钥时滤掉它。
