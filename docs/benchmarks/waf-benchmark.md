# WAF 检测基准（可复现）

> 生成命令：`go run ./scripts/waf-bench`（样本清单与断言逻辑见 `scripts/waf-bench/main.go`）
> 口径：内置防火墙引擎（默认全部 OWASP 检测器）；命中=引擎 CheckRequest 返回 Allow=false（仅 high/critical 威胁阻断）；每个请求追加唯一 query 规避决策缓存；延迟为单样本单次耗时（本机 CPU，仅供参考，非绝对性能承诺）。
> 局限：本文为本项目自测语料（23 攻击 + 24 良性），非第三方 BlazeHTTP 全量集；跨产品对比需在相同语料/机器上复测。

## 汇总

| 指标 | 结果 |
|------|------|
| 生成时间 | 2026-12-31T14:55:55+08:00 |
| 攻击样本 | 23（拦截 23） |
| 检出率 | 100.0% |
| 良性样本 | 24（误拦 0） |
| 误报率 | 0.0% |
| 平均检测延迟 | 1.72 ms（P50 0.79 ms / P95 5.62 ms） |

| 样本 | 类型 | 结果 | 命中检测器 | 延迟(ms) |
|------|------|------|-----------|---------|
| sqli_union_select | 攻击 | 拦截 | injection | 5.62 |
| sqli_or_1eq1 | 攻击 | 拦截 | xss | 1.20 |
| sqli_sleep | 攻击 | 拦截 | injection | 0.89 |
| sqli_comment_bypass | 攻击 | 拦截 | injection | 1.14 |
| xss_script_tag | 攻击 | 拦截 | xss | 1.14 |
| xss_img_onerror | 攻击 | 拦截 | xss | 1.84 |
| xss_svg_onload | 攻击 | 拦截 | xss | 0.73 |
| xss_javascript_uri | 攻击 | 拦截 | xss | 1.03 |
| cmd_injection_semicolon | 攻击 | 拦截 | owasp_top10 | 1.06 |
| cmd_injection_pipe | 攻击 | 拦截 | owasp_top10 | 0.42 |
| cmd_injection_backtick | 攻击 | 拦截 | injection | 0.47 |
| path_traversal_dotdot | 攻击 | 拦截 | owasp_top10 | 0.58 |
| path_traversal_encoded | 攻击 | 拦截 | owasp_top10 | 0.42 |
| path_traversal_win | 攻击 | 拦截 | owasp_top10 | 0.57 |
| xxe_external_entity | 攻击 | 拦截 | xxe | 0.34 |
| ssrf_localhost | 攻击 | 拦截 | owasp_top10 | 0.64 |
| ssrf_metadata | 攻击 | 拦截 | xss | 1.12 |
| deserialization_java | 攻击 | 拦截 | deserialization | 1.57 |
| sensitive_password_param | 攻击 | 拦截 | owasp_top10 | 5.51 |
| scanner_ua_sqlmap | 攻击 | 拦截 | user_agent | 0.40 |
| scanner_ua_nikto | 攻击 | 拦截 | user_agent | 14.11 |
| file_protocol_php | 攻击 | 拦截 | owasp_top10 | 2.46 |
| mass_assignment_proto | 攻击 | 拦截 | owasp_top10 | 0.87 |
| home | 良性 | 放行 |  | 0.50 |
| product_list | 良性 | 放行 |  | 1.94 |
| product_detail | 良性 | 放行 |  | 0.52 |
| search_normal | 良性 | 放行 |  | 0.87 |
| search_chinese | 良性 | 放行 |  | 1.06 |
| api_list | 良性 | 放行 |  | 0.75 |
| api_detail | 良性 | 放行 |  | 0.41 |
| api_login_json | 良性 | 放行 |  | 0.59 |
| api_create | 良性 | 放行 |  | 5.20 |
| api_update | 良性 | 放行 |  | 1.06 |
| api_delete | 良性 | 放行 |  | 0.65 |
| form_post | 良性 | 放行 |  | 3.37 |
| page_about | 良性 | 放行 |  | 12.79 |
| page_article | 良性 | 放行 |  | 0.43 |
| page_tag | 良性 | 放行 |  | 0.40 |
| robots | 良性 | 放行 |  | 0.40 |
| sitemap | 良性 | 放行 |  | 0.38 |
| favicon | 良性 | 放行 |  | 0.37 |
| css_asset | 良性 | 放行 |  | 0.38 |
| js_asset | 良性 | 放行 |  | 0.41 |
| image_asset | 良性 | 放行 |  | 0.79 |
| pagination_deep | 良性 | 放行 |  | 0.69 |
| order_query | 良性 | 放行 |  | 1.14 |
| jwt_header | 良性 | 放行 |  | 1.55 |
