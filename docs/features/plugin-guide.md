# WAF 插件扩展点指南（WAF-09）

> 适用版本：v3.2.0+ ｜ 代码位置：`internal/firewall/engine.go`、`examples/plugins/customdetector/`

## 1. 扩展点接口

WAF 引擎的检测链由两类检测器组成，二者接口一致（均定义在 `internal/firewall/engine.go`）：

```go
type CoreDetector interface {
    Name() string
    Detect(req *http.Request) ([]types.Threat, error)
}
```

| 方法 | 说明 |
|------|------|
| `Name()` | 检测器唯一名称；**同名注册会覆盖旧实现**（热更新语义） |
| `Detect(req)` | 返回 `[]types.Threat`；`Severity` 为 `high`/`critical` 时命中即阻断，`medium`/`low` 仅记录 |

## 2. 注册与热加载 API

```go
engine, _ := firewall.NewEngine(siteName, cfg)

// 注册（线程安全，可在运行期重复调用；同名替换）
engine.RegisterCoreDetector(customdetector.New("X-Scanner", "X-Scanner"))

// 注销
engine.UnregisterCoreDetector("X-Scanner")

// 诊断：列出当前全部核心/插件检测器
names := engine.ListCoreDetectors()
```

实现要点：

- 注册/注销/遍历均受引擎 `mutex` 保护，`CheckRequest` 会拷贝一份检测器切片后并发执行
- 插件检测器与内置检测器并行执行，任一返回 `high`/`critical` 威胁即阻断
- 插件返回错误会被包装为 `DetectorError`（可恢复级），按引擎失败策略处理
- 插件路径与内置路径共享 5 秒 WAF 决策缓存与日志/处罚链路（命中会记入访问日志并参与自动处罚计数）

## 3. 最小示例插件

完整可运行示例见 `examples/plugins/customdetector/detector.go`：

```go
package customdetector

type HeaderDetector struct {
    name   string
    header string
}

func New(name, header string) *HeaderDetector { /* ... */ }

func (d *HeaderDetector) Name() string { return d.name }

func (d *HeaderDetector) Detect(req *http.Request) ([]types.Threat, error) {
    if v := strings.TrimSpace(req.Header.Get(d.header)); v != "" {
        return []types.Threat{{
            Type: "plugin_custom", Message: "request carries " + d.header + " header",
            Severity: "high", RuleID: d.name,
        }}, nil
    }
    return nil, nil
}
```

接入位置：在创建站点防火墙引擎后（`internal/site-handler` / 启动装配处）调用
`engine.RegisterCoreDetector(customdetector.New("X-Scanner", "X-Scanner"))`。

## 4. 配置热加载

- 检测阈值/开关等参数由插件自身持有；配置变更时重新 `New()` 并 `RegisterCoreDetector` 同名替换即可即时生效
- 自定义**规则**（正则）仍走既有热加载通道：`PUT /api/v1/sites/:id/waf` 或控制台规则管理 → `CustomRuleDetector` 从 Redis 读取最新规则

## 5. 测试

`internal/firewall/plugin_test.go` 覆盖：注册/并列举、同名热替换生效、注销后不再命中、nil 安全。
