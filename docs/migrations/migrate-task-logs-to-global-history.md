# 服务器迁移手册：导入 task logs 到单用户全局历史

本文给服务器上的迁移 agent 执行。目标是把旧 botler 容器 `/config/task-logs/` 中的任务记录导入新版本的全局历史索引。

适用版本：`botler history status` 显示 `store_mode = global`，导入后 `schema_version = 2`。

不迁移：

- 旧 scoped `history.sqlite`；
- `history-scope.key`；
- `conversations/im.json`；
- M2 长期记忆；它应继续原样保留在 `/config/memory/`。

## 必须遵守

- 不删除、不移动、不改写 `/config/task-logs/`。
- 不删除 `/config/memory/store/`、`/config/memory/projects/`、提案或审批数据。
- 不把 `conversations/im.json` 当历史导入；新版本可能把它隔离为 `legacy-im.json`，这不是失败。
- 使用 DockerHub 上的固定版本 tag，不使用可变的 `latest`。迁移前由操作者提供镜像变量：

```bash
IMAGE=crossoverjie/botler-agent:<version>
```

- 迁移时先停止 bot 服务，避免 task logs 同时追加导致 dry-run 与实际结果不一致。
- 正式导入前必须通过 dry-run 和报告检查。
- 全程只使用部署原有 Docker Compose/容器挂载；不要新建空 `/config`。
- 自动召回使用操作者确认的值，迁移默认不开启；验收通过后可对单用户私聊启用。
- `TASK_LOG_RETENTION=0` 在全局 v2 中表示保留源日志并允许无截止时间导入。这与旧 scoped 版本“0 拒绝导入”不同，必须先由操作者确认长期保留源日志。
- 历史不按发送者分区：Telegram/WeChat allowlist 中所有仍被允许给 bot 发私聊消息的人共享同一份历史。若不允许，必须先收窄渠道 allowlist。
- 目标版本不支持群聊；迁移不配置或验证群聊行为，群消息必须在渠道入口被拒绝。
- 不自动执行 `history reanchor-source`；它只用于操作者确认的合法目录迁移或恢复。

## 0. 采集部署信息

确认容器、配置目录、数据目录和日志目录：

```bash
docker ps -a --filter name=botler
docker inspect botler --format '{{json .Mounts}}'
docker inspect botler --format '{{json .Config.Env}}'
```

若使用 Compose，进入 Compose 目录并确认服务名（下文假设为 `botler`）：

```bash
docker compose ps
docker compose config
```

容器内 task logs 默认目录是 `/config/task-logs`。如果旧配置设置了 `BOTLER_LOG_DIR`，以实际配置为准，但不要把路径改到 `/data`。

后续传给 `history import` 的那个目录会被记录为这批数据的 `import_root`（规范化绝对路径 + device + inode）。迁移固定使用 `/config/task-logs`，不要改传它的子目录或单个文件；挂载保护与 `history reanchor-source` 都以这一层目录为准。

如果宿主配置目录是 `/config` 以外的路径，以下变量按实际情况设置：

```bash
HOST_CONFIG=/path/to/botler-config
HOST_DATA=/path/to/botler-data
CONTAINER=botler
IMAGE=crossoverjie/botler-agent:<version>
```

只读取 retention 配置，不输出其他环境变量：

```bash
docker inspect botler --format '{{range .Config.Env}}{{println .}}{{end}}' | grep '^TASK_LOG_RETENTION='
grep '^TASK_LOG_RETENTION=' "$HOST_CONFIG/.env" 2>/dev/null || true
grep '^MEMORY_GROUP_WRITE=' "$HOST_CONFIG/.env" 2>/dev/null || true
```

记录旧值并向操作者确认迁移策略：

```bash
# 0 = 全局 v2 永久保留源 task logs 和对应历史；不要未经确认直接使用。
export TASK_LOG_RETENTION=0
# 迁移阶段默认关闭；验收成功后由操作者决定是否改为 1。
export HISTORY_AUTO_RECALL=0
```

`TASK_LOG_RETENTION=0` 的行为变化：旧 scoped M3 拒绝在 0 下导入；全局 v2 允许导入，但前提是源 task logs 本身不做自动删除。只有操作者明确接受长期保留源日志时才可使用 0。

若发现 `MEMORY_GROUP_WRITE`，把它记录为升级后删除的旧群聊配置；它不影响私聊 M2，也不需要为迁移失败。

## 1. 停止旧服务

Compose：

```bash
docker compose stop botler
```

普通容器：

```bash
docker stop botler
```

## 2. 检查是否为可迁移的干净状态

本方案不迁移旧 scoped 历史，但允许目标镜像在已成功迁移后重复执行（幂等恢复）。

先确认源日志目录存在且可读；如果默认目录不存在，停止而不是把挂载缺失当空目录：

```bash
test -d "$HOST_CONFIG/task-logs"
test -r "$HOST_CONFIG/task-logs"
find "$HOST_CONFIG/task-logs" -maxdepth 1 -type f -name '*.jsonl' | sort | head
```

旧配置使用自定义 `BOTLER_LOG_DIR` 时，把上述路径和后续命令中的 `/config/task-logs` 替换为实际容器路径。

`history-scope.key` 是旧 scoped M3 的明确标志。发现它时**立即停止**并报告给操作者，不要删除。

如果只有 `history-import-sources.json` 而没有 `history.sqlite`，说明现有派生状态不完整，也停止并报告。

已有 `history.sqlite` 时不要自行删除：第 5 步必须用目标镜像确认它是 `store_mode=global`、`schema_version=2`。后续 `history status` 若报告 v1 或未知 schema，停止。

```bash
test ! -e "$HOST_CONFIG/memory/history-scope.key"
if [ -e "$HOST_CONFIG/memory/history-import-sources.json" ]; then
  test -e "$HOST_CONFIG/memory/history.sqlite"
fi
```

失败时报告“检测到旧 scoped 或残缺的 M3 派生状态，需要人工确认”，不要继续，也不要自动删除。

## 3. 备份配置

备份必须包含 task logs、M2、`.env`、`providers.json`、schedules、contacts 和微信状态。使用私有权限创建备份，不输出 `.env` 内容：

```bash
umask 077
BACKUP="$HOST_CONFIG.backup-$(date -u +%Y%m%dT%H%M%SZ).tar.gz"
tar -C "$(dirname "$HOST_CONFIG")" -czf "$BACKUP" "$(basename "$HOST_CONFIG")"
test -s "$BACKUP"
```

## 4. 拉取并切换到目标镜像

```bash
docker pull "$IMAGE"
docker image inspect "$IMAGE" --format '{{.Id}} {{.RepoDigests}}'
```

Compose：只修改 `botler` 服务的 `image`，保留原 `volumes`、端口和渠道配置，并增加以下环境变量：

```yaml
environment:
  HISTORY_SEARCH_ENABLED: "1"
  HISTORY_AUTO_RECALL: "${HISTORY_AUTO_RECALL:-0}"
  HISTORY_INDEX_INTERVAL: "5m"
  TASK_LOG_RETENTION: "${TASK_LOG_RETENTION:-0}"
```

普通 `docker run`：

```bash
docker run -d --name botler --restart unless-stopped \
  -e TZ=Asia/Shanghai \
  -e HISTORY_SEARCH_ENABLED=1 \
  -e HISTORY_AUTO_RECALL="$HISTORY_AUTO_RECALL" \
  -e HISTORY_INDEX_INTERVAL=5m \
  -e TASK_LOG_RETENTION="$TASK_LOG_RETENTION" \
  -p 8900:8900 \
  -v "$HOST_CONFIG:/config" \
  -v "$HOST_DATA:/data" \
  "$IMAGE"
```

正式导入前服务应保持停止。普通 Docker 可以保存启动命令但不启动，直到第 7 步。

`TASK_LOG_RETENTION=0` 表示不自动删除源 task logs，导入副本也没有人为过期时间。以后如需自动清理，必须同时调整源策略并接受对应历史副本同步删除。

`HISTORY_AUTO_RECALL=0` 是迁移阶段默认值。验收成功后，操作者可以按需启用 `HISTORY_AUTO_RECALL=1`。

## 5. 验证镜像是 global history 版本

Compose：

```bash
docker compose run --rm --no-deps botler history status
```

普通 Docker：

```bash
docker run --rm \
  -e HISTORY_SEARCH_ENABLED=1 \
  -e TASK_LOG_RETENTION="$TASK_LOG_RETENTION" \
  -v "$HOST_CONFIG:/config" \
  -v "$HOST_DATA:/data" \
  "$IMAGE" history status
```

必须满足：

```json
{
  "store_mode": "global"
}
```

如果命令要求 `--anonymous`、输出旧 scope 字段，或 `store_mode` 不是 `global`，说明镜像不是目标版本，停止迁移。

允许的状态只有：

- 全新迁移：`available=false`、`schema_version=0`；
- 已成功迁移后重跑：`available=true`、`schema_version=2`。

如果看到 `schema_version=1`、其他版本或未知状态，停止并报告，不自动重建。

## 6. Dry-run

Compose：

```bash
docker compose run --rm --no-deps \
  -e HISTORY_SEARCH_ENABLED=1 \
  -e TASK_LOG_RETENTION="$TASK_LOG_RETENTION" \
  botler history import --dry-run /config/task-logs
```

普通 Docker：

```bash
docker run --rm \
  -e HISTORY_SEARCH_ENABLED=1 \
  -e TASK_LOG_RETENTION="$TASK_LOG_RETENTION" \
  -v "$HOST_CONFIG:/config" \
  -v "$HOST_DATA:/data" \
  "$IMAGE" history import --dry-run /config/task-logs
```

保存完整 JSON 报告。验收条件：

- 退出码必须为 `0`；
- `expired` 必须为 `0`；
- 如果没有源日志，`accepted = duplicate = 0` 可接受；
- `corrupt > 0` 时记录数量并继续，但最终报告必须包含该值；
- `skipped` 是策略跳过的记录（self-heal、重复、纯命令、失败或空正文），不是迁移失败；
- 全新迁移的 dry-run 前后不得创建 `history.sqlite` 或 `history-import-sources.json`；恢复重跑时已有 v2 文件的内容和修改时间不得变化；任何情况下都不得出现 `history-scope.key`。

如果 `expired > 0`，停止并报告 retention 配置不正确。

## 7. 正式导入

Compose：

```bash
docker compose run --rm --no-deps \
  -e HISTORY_SEARCH_ENABLED=1 \
  -e TASK_LOG_RETENTION="$TASK_LOG_RETENTION" \
  botler history import /config/task-logs
```

普通 Docker：

```bash
docker run --rm \
  -e HISTORY_SEARCH_ENABLED=1 \
  -e TASK_LOG_RETENTION="$TASK_LOG_RETENTION" \
  -v "$HOST_CONFIG:/config" \
  -v "$HOST_DATA:/data" \
  "$IMAGE" history import /config/task-logs
```

验收条件：

- 退出码为 `0`；
- 实际报告的 `accepted` 应等于 dry-run 的 `accepted`；
- `expired` 仍为 `0`；
- `/config/task-logs/` 文件数量和大小未变化；
- `/config/memory/store/`、`projects/`、提案目录未被修改。

## 8. 幂等检查

再次执行第 6 步的 dry-run。

期望：

```text
accepted = 0
expired = 0
accepted + duplicate
```

第二次的 `accepted + duplicate` 应与第一次 dry-run 相同，允许 `skipped` 和 `corrupt` 保持不变。

如果 `accepted > 0`，说明第一次导入未完整提交、源日志发生了变化，或镜像版本不正确；继续排查，不要直接启动服务。

## 9. 初始归档回填与状态

全局 v2 首次启动时会在后台立即扫描已有 `conversations-v2/`。如果要求服务启动前就完成全部归档回填，可先执行一次显式重建。

Compose：

```bash
docker compose run --rm --no-deps \
  -e HISTORY_SEARCH_ENABLED=1 \
  -e TASK_LOG_RETENTION="$TASK_LOG_RETENTION" \
  botler history rebuild
```

普通 Docker：

```bash
docker run --rm \
  -e HISTORY_SEARCH_ENABLED=1 \
  -e TASK_LOG_RETENTION="$TASK_LOG_RETENTION" \
  -v "$HOST_CONFIG:/config" \
  -v "$HOST_DATA:/data" \
  "$IMAGE" history rebuild
```

`history rebuild` 必须保留已导入 task logs 的 manifest，不得删除 task logs、M2 或归档源。它只回放 manifest 已记录的导入批次，不扫描 `/config/task-logs` 发现新文件；新文件必须通过 `history import`。已有 `conversations-v2/` 为空时也可跳过显式重建，由首次启动的后台回填完成。

执行与第 5 步相同的 `history status`，现在必须满足：

```json
{
  "available": true,
  "store_mode": "global",
  "schema_version": 2
}
```

`records` 必须不少于正式导入报告的 `accepted`。

如果状态不符合，停止并保留 `/config`，不要回滚为“删除 task logs”的修复方式。

## 10. 启动服务

Compose：

```bash
docker compose up -d --force-recreate botler
```

普通 Docker：使用第 4 步保存的同一组 `docker run` 参数启动。

```bash
docker ps --filter name=botler
docker logs --tail=100 botler
```

服务启动后再次确认：

```bash
docker exec botler botler history status
```

要求：

- `store_mode = global`；
- `schema_version = 2`；
- `available = true`；
- `pending_deletions = 0`，否则继续观察维护日志。

## 11. 功能验收

可选但不涉及输出正文，只输出命中数量。先由操作者提供一个不含敏感信息的旧日志关键词：

```bash
docker exec botler botler history search "<non-sensitive-keyword>"
```

必须不需要 `--anonymous`，且能从结果中看到旧记录的稳定 ID、时间和项目。

再做跨渠道验收：

1. 在 Telegram 发送一个已知短语。
2. 等待一个 `HISTORY_INDEX_INTERVAL`，或执行 `docker exec botler botler history rebuild`。
3. 在 WeChat 让 bot 搜索该短语。
4. 反向重复一次。

本次迁移只导入旧 task logs；新对话跨渠道可见依赖 global v2 的归档索引。

## 12. 迁移报告

向操作者报告：

- 使用的新镜像 tag 和 digest；
- 本次确认的 `TASK_LOG_RETENTION` 与 `HISTORY_AUTO_RECALL`；
- 已发现并将在升级后删除的旧 `MEMORY_GROUP_WRITE` 配置；
- Telegram/WeChat allowlist 中会共享历史的发送者范围；
- 备份文件路径；
- dry-run 报告；
- 正式导入报告；
- 幂等复查报告；
- `history status` 关键字段；
- 源 task logs 数量/大小前后对比；
- `corrupt` 和 `skipped` 数量；
- 跨渠道验收结果。

不要输出 task log 正文、`.env`、token 或 provider 密钥。

## 停止条件

出现以下任一情况立即停止并向操作者报告：

- 发现 `history-scope.key`、`schema_version` 不是 0（全新）或 2（已完成），或残缺 manifest；
- `store_mode` 不是 `global`；
- 镜像仍要求 `--anonymous`；
- task logs 目录不存在、不可读，或后台维护报告“整批来源异常消失/挂载异常”；
- dry-run 或导入退出码非 0；
- `expired > 0`；
- 导入后重复 dry-run 仍出现 `accepted > 0`；
- 源 task logs 被修改或删除；
- M2 文件被修改；
- `schema_version` 不是 2；
- 数据库不可用或维护状态持续存在未完成删除。

## 回滚

迁移只新增 M3 派生文件，不修改 task logs 和 M2。需要回滚时：

1. 停止新容器。
2. 恢复备份目录中的配置和数据。
3. 使用旧镜像 tag 和原挂载重新启动。
4. 验证旧版本能读取原 task logs、M2、schedules 和微信状态。

不要通过删除 task logs 来回滚数据库问题。
