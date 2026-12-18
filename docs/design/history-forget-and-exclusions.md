# 历史强删除、摘要撤销与持久排除

状态：独立待实现设计。本文处理 M2 `forget`、会话归档、滚动摘要、全局 M3 和导入日志之间的一致性；不是“删除 scope”方案的一部分。

相关文档：

- [单用户全局历史检索方案](./single-user-global-history.md)
- [M3 历史检索与验证](./memory-phase-m3-history-search.md)

## 删除语义

- `/memory delete <id>` 只删除 M2 条目并写 M2 墓碑，不承诺删除原始对话；同一事实仍可能通过历史搜索找回。
- `/memory forget <id|--match ...>` 是跨存储强删除，覆盖 M2、引用记录的滚动摘要、会话归档和 M3。
- `botler history delete` 只删除指定历史及 M3 索引，不清除 M2。
- 对不可变 task logs，强删除不改写源文件；它删除 M3 行并写持久排除记录，防止 rebuild 或重导恢复。
- 普通 DELETE 不等于物理介质永久擦除；WAL、备份、操作系统快照和已发送给模型服务的副本必须如实提示。

## 稳定记录 ID

排除规则不能依赖 rebuild 后变化的数据库自增 ID：

- 会话归档记录 ID 来自归档写入时生成的稳定随机 ID，M3 中使用固定的 `arc_` 前缀；重建不会改变。
- 导入 task-log 记录 ID 由 `source_type + task_id + phase + started_at + 文件内序号 + content_hash` 做 SHA-256 派生；源文件不变时跨 rebuild 和重复导入稳定。
- 排除项同时保存 `record_id` 和 `content_hash`。精确来源命中 `record_id`；当同一日志被移动、复制或行号变化导致派生 ID 改变时，使用 `content_hash` 阻止同一正文复活。
- `content_hash` 匹配是保守策略：两段完全相同的正文可能一起被排除，取舍是“遗忘优先于召回”。

## 滚动摘要确实存在

第二阶段后半的滚动摘要已经实现，不是未来组件。每个会话的状态位于：

```text
BOTLER_CONFIG_DIR/conversations-v2/<opaque-session>/state.json
```

摘要保存 `source_records` 稳定 ID。只要当前摘要引用任一待删除归档记录，就必须整份撤销摘要并原子保存状态，因为自由文本摘要不能精确删掉其中一句。

摘要与删除并发时遵守：

1. 摘要生成先取会话 `summary.lock`，只在快照和提交时短暂取得 `data.lock`；模型调用期间不持有数据锁。
2. 删除方取 M2 写锁后取得目标会话的 `data.lock`，从撤销摘要、写排除和更新归档一直持有到源记录删除完成。
3. 删除期间后台摘要不能取得新快照；删除前已经生成的旧快照在最终提交时重新取得 `data.lock`，校验来源 ID、digest 和 epoch。记录已删除或摘要已撤销时拒绝提交。
4. 因此后台摘要既不能在删除窗口重新读到目标记录，也不能用旧快照把内容写回。

## 持久排除账本

排除记录必须放在 SQLite 之外，否则 rebuild 会把它一起删除。固定位置：

```text
BOTLER_CONFIG_DIR/memory/history-exclusions.jsonl
```

目录 `0700`，文件 `0600`。文件只追加 NDJSON，每行结构：

```json
{
  "version": 1,
  "record_id": "...",
  "content_hash": "...",
  "reason": "forget",
  "created_at": 0,
  "checksum": "..."
}
```

`checksum` 是规范化字段的 SHA-256，不保存原文。所有追加必须先 fsync，再删除任何来源或 M3 行。

导入、rebuild 和查询在 SQL 前后都检查账本：

- `record_id` 或 `content_hash` 命中时不可写入或返回；
- 已存在的 M3 行在删除完成前也必须被过滤；
- rebuild 清空并重建 `history.sqlite`，但绝不删除或重建排除文件。

损坏处理：

- 文件不存在表示空排除集；
- 无换行的最后一行视为崩溃留下的未提交尾部，持锁恢复时截断；
- 任一完整行解析失败或 checksum 不符时 fail closed：禁止新的导入、rebuild 和读取历史，`history status` 报告错误并保留 `.bak`；
- 不能用空排除集覆盖损坏文件，否则会重新暴露已遗忘内容。

## 删除顺序

涉及会话归档的强删除：

1. 取得 M2 写锁，再取得目标会话归档的 `data.lock`；
2. 写入 M2 墓碑并 fsync；
3. 在实际来源中定位精确记录 ID，计算内容 hash；
4. 若当前摘要引用目标，撤销整份摘要并原子保存、fsync；
5. 向 `history-exclusions.jsonl` 追加 ID/hash 并 fsync；
6. 写入共享 `DeletionIntent` 并 fsync，搜索据此立即隐藏；
7. 重写归档段、更新 `DeletedRanges`/epoch 状态并 fsync，再释放归档锁；
8. 让 M3 工作器在同一事务删除正文、bigram/unigram 和 FTS，并确认历史消费者；
9. 全部消费者确认后删除 `DeletionIntent`，排除项永久保留。

若在第 7 步前退出，排除文件和旧快照校验阻止 rebuild 或摘要恢复内容；若在归档删除后退出，`DeletionIntent` 继续隐藏 M3 行并驱动剩余删除。

只涉及已导入 task logs 的删除不需要归档数据锁，但仍遵守：

1. 写排除项并 fsync；
2. 写 `DeletionIntent` 并 fsync；
3. 删除 M3 行并确认；
4. 保留排除项，源 task logs 不改写。

## 恢复与显式重建

- 崩溃恢复先加载排除账本；账本损坏时不得继续导入、rebuild 或恢复删除。
- `history rebuild` 只读取删除后的归档和 manifest 中已记录的批次，再经过排除账本过滤；不能从旧摘要、旧 FTS 或备份重新取回已排除正文。
- 如果来源合法迁移导致路径或根身份变化，先走单独的 `history reanchor-source` 流程，不改变排除项。
- 备份、WAL 和快照可能继续保留旧字节；管理界面和命令必须说明这一边界。

## 验收

- rebuild 和重复导入都不能恢复 `forget` 或 `history delete` 排除的正文。
- 归档记录在 rebuild 前后具有相同稳定 ID；行号变化时 content hash 仍能阻止恢复。
- 摘要生成与删除并发时，删除前快照不能提交，删除后快照不包含目标记录。
- 删除在任一步骤崩溃后，搜索先保持隐藏，重启后完成剩余删除。
- 排除文件尾部半行可安全截断；完整坏行或 checksum 错误会阻止导入、rebuild 和读取，而不是当空表。
- M2 `delete` 不宣称删除历史；M2 `forget` 明确执行跨层删除并报告物理介质边界。
