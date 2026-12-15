# 4zpier 与远程节点

远程节点不共享控制面的磁盘：它经节点面（`/node/api/*`）拉取案例、回推自己写的文件，经规则推送拿规则库的新版本；控制台与 Hub 经一台 socks5 中继发布给节点。部署服务与打隧道这两块通用能力在伴生模块 `github.com/c1ayooo/4zpier`（同级检出 `../4zpier`，`go.mod` 用 `replace` 指向）。

## 4zpier 的两块能力

- `pier/deploy`：经 SSH 把一个服务部署到 Linux 主机——按摘要只上传变化的文件、装托管（有 systemd 用 systemd，没有用 nohup）、健康检查（TCP / HTTP / 命令）、启停、卸载、看日志。主机指纹首次信任并记录（`<数据目录>/pier-known-hosts.json`），之后变化即拒绝；口令只在内存和传输中存在。部署不回滚，每一步结果在返回状态里，再执行一次收敛。
- `pier/tunnel`：经中继把本机端口反向发布出去。中继是开了 BIND 的 socks5（`4zpier relay` 或 `4zrouter -L 'socks5://user:pass@:PORT?bind=true'`）；引擎是一个 4zrouter 子进程，每个转发一条 `rtcp://[绑定地址]:发布端口/本机地址`。发布端口逐个探测可达性，拒绝的原因只出现在中继日志里。
- `cmd/4zpier`：命令行（`relay`、`publish`、`probe`、`deploy`、`status/stop/start/restart/remove/logs`），每个命令在标准输出打印 JSON。接口与已知限制见该模块的 `docs/4zpier.md`。

## 控制面经中继发布 Hub 与控制台

启动实例时用 `-router-relay host:port`（可选 `-router-auth user:pass`、`-router-port`、`-router-console-port`、`-router-publish-addr`、`-router-join-host`、`-router-bin`）指到中继：控制面以 4zrouter 子进程把 Hub 与控制台两个端口反向发布到中继，`/api/nodes/join` 返回的 `server_url` 与 `api_url` 改为中继上的地址（详见[架构](01-architecture.md#11-节点与执行位置)）。发布端口可绑在中继的回环地址上，只让中继本机的节点可达。

节点上的会话和 commander 都按实例的 `--agent-api-base` 访问控制面，所以这个值要写成**节点可达的控制台地址**：发布端口绑在中继的回环地址（`-router-publish-addr 127.0.0.1`）时，中继所在机器上的节点直接访问 `http://127.0.0.1:<控制台发布端口>`，而控制面本机的会话要经一条 SSH 本地转发（`ssh -L 127.0.0.1:<控制台发布端口>:127.0.0.1:<控制台发布端口> root@<中继主机>`）才到得了同一个回环端口；或者把发布地址绑到节点能访问的地址并直接用那个地址。`--agent-api-base` 与 `api_url` 不填成同一个可达地址时，远端节点上的执行者调不到控制台。

## 已部署节点

节点上跑 `zrcin node run --join <接入文件> --scan <cyber-scan>`：

- 接入文件（0600）由控制面在部署时下发，字段：`server_url`（带 Hub 凭据的地址）、`api_url`（控制台地址）、`node_token`、`node_id`、`node_name`、`workspace`（与平台相同绝对路径的工作目录）、`rules_dir`（规则库副本，交给 `cyber-scan` 的 `CYBER_RULES_DIR`）。
- 节点代理做三件事：看护 `cyber-scan` 进程（以 `--transport web --server-url … --node-id … --node-name … --config <状态目录>/node.yaml` 启动）；长轮询节点面取命令并回执；每 20 秒发心跳（版本、二进制路径、系统架构、工作目录、scan 是否在跑、规则库版本）。
- 节点记录在 `<数据目录>/pier-nodes.json`，只存令牌摘要；Hub 把节点列为 `scan_<id>`。
- 案例文件同步与规则热更新见[规则库](rules.md#热更新)与[架构](01-architecture.md#11-节点与执行位置)。

## 一键部署远程节点

操作员接口 `POST /api/pier/deploy-node`（请求体：主机连接与口令或私钥、节点名、可选项目、中继配置与发布端口）、`GET /api/pier/nodes`、`POST /api/pier/nodes/{id}/redeploy`。一次部署按步执行并把每步结果回报，失败不偷偷回滚，再执行会收敛：

1. **中继**（`relay.mode=deploy` 才做）：上传 4zrouter 并把中继部署成主机上的服务，参数带 `?bind=true`；然后把本机 Hub 与控制台经 `pier/tunnel` 发布到它，发布地址交给 `/api/nodes/join`。`relay.mode=existing` 只用已运行的中继（`addr` 与 `auth`），`none` 不建隧道（只用现有发布地址）。
2. **节点记录与令牌**：登记节点并签发令牌（只在接入文件里出现），令牌摘要进登记文件。
3. **节点包**：把当前 `zrcin`、`cyber-scan`、接入文件，以及（本地有时）`4zrouter` 上传到节点目录（默认 `/opt/4zpier/node-<id前8位>`），装成服务 `zrcin-node-<id前8位>` 启动；`4zrouter` 放在 `cyber-scan` 旁边，节点的 `pier_tunnel` 工具不用另给引擎路径。规则库不随包上传：节点上线后由规则推送按当前版本下发（先内容、后触发）。
4. **等心跳**：在时限内等节点登记里出现这个节点的心跳（`scan_running` 就绪）。
5. **可选绑定项目**：请求带 `project` 时把这个节点加入项目节点白名单，项目还没有默认节点时设为默认。

主机的口令只在这一次请求的内存里使用，不写日志、不落盘；主机指纹记录在 `<数据目录>/pier-known-hosts.json`。部署记录与中继配置（地址、认证、发布端口）存在 `<数据目录>/pier-deploy.json`（0600）。

**重启收敛**：实例重启后按这条部署记录自动恢复发布（`cmd/zrcin/pier_api.go` 的恢复循环），已部署的节点自己回连，不需要重新部署。恢复失败（中继暂时够不着、引擎不在、Hub 未起）按 5 秒起步、上限 5 分钟的退避重试并逐次记日志；恢复成功与部署成功时，若启动时没有配置 `-router-relay` 的发布口径，就把发布地址交给 `/api/nodes/join` 的 join 口径。
