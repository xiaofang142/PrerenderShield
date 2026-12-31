# 语义分析引擎 PoC（WAF-12）

> 状态：PoC（可编译、有测试、可作插件注册），**未接入默认检测链**。
> 代码：`internal/firewall/semantic/` ｜ 测试：`internal/firewall/semantic/semantic_test.go`

## 1. 为什么需要

现有 15 个检测器以正则/特征匹配为主（与雷池 SafeLine 的语义分析引擎相比，存在被注释分隔 `1/**/OR/**/1=1`、
大小写混淆、空白变形、编码变体绕过的问题）。本 PoC 验证"先词法切分、再基于 token 序列与结构化上下文判定"
的路线是否可以落地在现有 Go 检测器体系内。

## 2. 实现思路

1. **预处理**：去除 SQL 行注释（`--`、`#`）与块注释（`/* */`）并替换为空格；压缩空白
2. **词法切分**（`tokenize`）：数字 → `tokNumber`；标识符/关键字/函数名 → `tokWord`；其余字符 → `tokOperator`；
   引号作为运算符保留（保留 `' OR '1'='1` 的闭合边界）
3. **结构判定**（`Analyze`）：在剥离引号后的 token 流上做上下文匹配

| 语义特征 | 判定方式 | 示例 | 评分 |
|---------|---------|------|------|
| 恒等条件 `sqli_tautology` | `or/and` 后紧跟 `<字面量> = <同字面量>` | `1 OR 1=1`、`admin' OR '1'='1`、`1'/**/OR/**/1=1--` | 0.9 |
| 联合查询 `sqli_union` | `union [all] select` token 序列 | `1 UNION SELECT password FROM users` | 0.9 |
| 堆叠语句 `sqli_stacked` | `;` 后紧跟 SQL 起始关键字 | `1; DROP TABLE users` | 0.9 |
| 时间盲注 `sqli_time` | `sleep(` / `pg_sleep(` / `benchmark(` / `waitfor delay` | `1 AND SLEEP(5)`、`1; WAITFOR DELAY '0:0:5'` | 0.85~0.9 |
| 文件读写 `sqli_file` | `load_file(` / `xp_cmdshell(` / `into outfile\|dumpfile` | `1 AND LOAD_FILE('/etc/passwd')` | 0.9 |
| 命令注入 `cmd_injection` | 命令分隔符（`;` `\|` `&` `` ` `` `$` `&&`）+ shell 命令 token（`cmd=value` 参数形态排除） | `127.0.0.1; cat /etc/passwd` | 0.85 |

返回值：`Result{Malicious, Category, Reason, Score, Tokens}`，便于日志溯源与调试。

## 3. 作为插件启用

语义分析实现了 `firewall.CoreDetector`，可通过插件扩展点注册（见 `docs/features/plugin-guide.md`）：

```go
engine.RegisterCoreDetector(semantic.NewDetector())
```

命中生成 `Type=semantic_<category>`、`Severity=high` 的威胁，与内置检测器并行生效。

## 4. 测试

`go test ./internal/firewall/semantic/ -count=1`：15 类攻击样例（覆盖 6 类特征）+ 9 个良性样例 +
Detector 集成（URL query 命中 / 良性请求不误报）全部通过。

## 5. 已知局限与路线图

- 当前为**规则化的 token 序列分析**，不是完整 SQL 语法树/状态机（未做 JOIN/子查询嵌套/编码归一化）
- 未做 URL/Unicode 多轮解码归一化（由上游 URL 解析处理常规解码）
- 不覆盖 NoSQL/XSS 语义上下文（XSS 仍需 DOM 解析器）
- 路线图：v3.3 起扩充为语法树分析并默认启用；与内置 injection 检测器去重合并
