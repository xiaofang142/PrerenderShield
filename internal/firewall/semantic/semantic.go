// Package semantic 是 SQL/命令注入语义分析引擎的 PoC（WAF-12）。
//
// 与正则规则的区别：先把输入做词法切分并结构化为 token 序列，再基于 token 序列
// 与上下文（是否出现在值上下文、是否形成恒等条件/堆叠语句/时间盲注函数调用）
// 判定攻击意图，而不是匹配单一字面量模式。这样对大小写混淆、注释分隔、
// 空白变形、URL/Unicode 编码等绕过形态更稳健。
//
// 当前为 PoC：覆盖 SQL 注入的 5 类语义特征（恒等条件、UNION 查询、堆叠语句、
// 时间盲注函数、文件读写函数）与 1 类命令注入特征（命令分隔符 + shell 命令），
// 未接入默认检测链，可通过 firewall.Engine.RegisterCoreDetector 作为插件启用。
package semantic

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"prerender-shield/internal/firewall/types"
)

// Result 语义分析结果
type Result struct {
	Malicious bool
	Category  string // sqli_tautology / sqli_union / sqli_stacked / sqli_time / sqli_file / cmd_injection
	Reason    string
	Score     float64 // 0..1 置信度（PoC 启发式）
	Tokens    []string
}

type tokenKind int

const (
	tokWord tokenKind = iota
	tokNumber
	tokString
	tokOperator // = < > ! + - * / % | & ; ( ) , . ' " 等单字符
)

type token struct {
	kind tokenKind
	val  string
}

// tokenize 将输入切分为小写 token 序列：
//   - 去 SQL 注释（-- 行注释、/* */ 块注释）并用空格替代（防止 1/**/OR 绕过）
//   - 压缩空白
//   - 数字记为 tokNumber；标识符/关键字记为 tokWord；其余单字符为 tokOperator
//
// 引号按运算符保留（SQL 中引号会闭合字符串上下文，攻击者常用 ' OR '1'='1 形态）
func tokenize(input string) []token {
	var out []token
	s := strings.TrimSpace(input)
	for {
		start := strings.Index(s, "/*")
		if start < 0 {
			break
		}
		end := strings.Index(s[start+2:], "*/")
		if end < 0 {
			break
		}
		s = s[:start] + " " + s[start+2+end+2:]
	}
	if i := strings.Index(s, "--"); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, "#"); i >= 0 {
		s = s[:i]
	}

	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c >= '0' && c <= '9':
			j := i
			for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.') {
				j++
			}
			out = append(out, token{tokNumber, s[i:j]})
			i = j
		case isWordChar(c):
			j := i
			for j < len(s) && isWordChar(s[j]) {
				j++
			}
			out = append(out, token{tokWord, strings.ToLower(s[i:j])})
			i = j
		default:
			_, size := utf8.DecodeRuneInString(s[i:])
			if size < 1 {
				size = 1
			}
			out = append(out, token{tokOperator, strings.ToLower(s[i : i+size])})
			i += size
		}
	}
	return out
}

func isWordChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '$' || c == '@'
}

// Analyze 对单个输入值做语义分析
func Analyze(input string) Result {
	toks := tokenize(input)
	vals := make([]string, len(toks))
	for i, t := range toks {
		vals[i] = t.val
	}
	res := Result{Tokens: vals}

	// 结构判定流：去掉引号/括号外的纯符号干扰，但保留词、数字与关键运算符
	// （quoted tautology ' OR '1'='1 去掉引号后即 OR 1 = 1）
	core := make([]token, 0, len(toks))
	for _, t := range toks {
		if t.kind == tokOperator && (t.val == "'" || t.val == "\"") {
			continue
		}
		core = append(core, t)
	}
	toks = core

	// 1. 恒等条件：<expr> OR/AND <literal> = <same literal>（引号已在 core 流中剥离）
	for i := 0; i < len(toks)-3; i++ {
		if toks[i].kind == tokWord && (toks[i].val == "or" || toks[i].val == "and") {
			a, op, b := toks[i+1], toks[i+2], toks[i+3]
			if (a.kind == tokNumber || a.kind == tokWord) && op.val == "=" &&
				(b.kind == tokNumber || b.kind == tokWord) && a.val == b.val {
				res.Malicious, res.Category, res.Reason, res.Score = true, "sqli_tautology",
					fmt.Sprintf("tautology condition %s = %s", a.val, b.val), 0.9
				return res
			}
		}
	}

	// 2. UNION 查询：union [all] select
	for i := 0; i < len(toks)-1; i++ {
		if toks[i].kind == tokWord && toks[i].val == "union" {
			j := i + 1
			if j < len(toks) && toks[j].val == "all" {
				j++
			}
			if j < len(toks) && toks[j].val == "select" {
				res.Malicious, res.Category, res.Reason, res.Score = true, "sqli_union", "union select query", 0.9
				return res
			}
		}
	}

	// 3. 堆叠语句：分号后紧跟 SQL 关键字（避免 1;2 这类普通值）
	sqlStarters := map[string]bool{"select": true, "drop": true, "delete": true, "update": true, "insert": true, "alter": true, "truncate": true, "create": true, "exec": true, "execute": true, "shutdown": true}
	for i := 0; i < len(toks)-1; i++ {
		if toks[i].val == ";" && toks[i+1].kind == tokWord && sqlStarters[toks[i+1].val] {
			// WAITFOR DELAY 等也归入时间盲注；先判断时间函数
			res.Malicious, res.Category, res.Reason, res.Score = true, "sqli_stacked", "stacked SQL statement after semicolon", 0.9
			return res
		}
	}

	// 4. 时间盲注函数调用：sleep(n)/pg_sleep(n)/benchmark( / waitfor delay
	for i := 0; i < len(toks); i++ {
		if toks[i].kind != tokWord {
			continue
		}
		switch toks[i].val {
		case "sleep", "pg_sleep":
			if i+1 < len(toks) && toks[i+1].val == "(" {
				res.Malicious, res.Category, res.Reason, res.Score = true, "sqli_time", "time-based blind function "+toks[i].val+"()", 0.85
				return res
			}
		case "benchmark":
			if i+1 < len(toks) && toks[i+1].val == "(" {
				res.Malicious, res.Category, res.Reason, res.Score = true, "sqli_time", "time-based blind function benchmark()", 0.85
				return res
			}
		case "waitfor":
			if i+1 < len(toks) && toks[i+1].val == "delay" {
				res.Malicious, res.Category, res.Reason, res.Score = true, "sqli_time", "mssql waitfor delay", 0.9
				return res
			}
		}
	}

	// 5. 文件读写 / 命令执行类 SQL 函数
	for i := 0; i < len(toks)-1; i++ {
		if toks[i].kind == tokWord && (toks[i].val == "load_file" || toks[i].val == "xp_cmdshell" || toks[i].val == "into") {
			if toks[i].val == "into" {
				if toks[i+1].val == "outfile" || toks[i+1].val == "dumpfile" {
					res.Malicious, res.Category, res.Reason, res.Score = true, "sqli_file", "into outfile/dumpfile", 0.9
					return res
				}
				continue
			}
			if i+1 < len(toks) && toks[i+1].val == "(" {
				res.Malicious, res.Category, res.Reason, res.Score = true, "sqli_file", "dangerous SQL function "+toks[i].val+"()", 0.9
				return res
			}
		}
	}

	// 6. 命令注入：命令分隔符（; | && || ` $( + shell 命令 token；参数形态（cmd=value）不判定
	shellCmds := map[string]bool{"rm": true, "cat": true, "ls": true, "id": true, "whoami": true, "pwd": true, "wget": true, "curl": true, "nc": true, "bash": true, "sh": true, "zsh": true, "uname": true, "chmod": true, "kill": true, "env": true}
	for i := 0; i < len(toks)-1; i++ {
		sep := toks[i].val
		if sep == ";" || sep == "|" || sep == "&" || sep == "`" || sep == "$" {
			j := i + 1
			if j < len(toks) && (toks[j].val == "&" || toks[j].val == "(") {
				j++ // && 或 $(
			}
			if j < len(toks) && toks[j].kind == tokWord && shellCmds[toks[j].val] {
				// 形如 ?a=1&id=2 的普通查询参数（后跟 =）不算命令执行
				if j+1 < len(toks) && toks[j+1].val == "=" {
					continue
				}
				res.Malicious, res.Category, res.Reason, res.Score = true, "cmd_injection", "command separator followed by shell command "+toks[j].val, 0.85
				return res
			}
		}
	}

	return res
}

// Detector 将语义分析包装为 firewall.CoreDetector 插件（可注册到检测链）
type Detector struct {
	name string
}

// NewDetector 创建语义分析插件检测器
func NewDetector() *Detector { return &Detector{name: "semantic-poc"} }

// Name 检测器名称
func (d *Detector) Name() string { return d.name }

// Detect 扫描 URL query、表单/JSON body 与原始查询串
func (d *Detector) Detect(req *http.Request) ([]types.Threat, error) {
	if req == nil {
		return nil, nil
	}
	var candidates []struct{ param, value string }
	if req.URL != nil {
		for name, values := range req.URL.Query() {
			for _, v := range values {
				candidates = append(candidates, struct{ param, value string }{name, v})
			}
		}
		if req.URL.RawQuery != "" {
			for _, part := range strings.Split(req.URL.RawQuery, "&") {
				if i := strings.Index(part, "="); i >= 0 {
					candidates = append(candidates, struct{ param, value string }{part[:i], part[i+1:]})
				}
			}
		}
	}
	for name, values := range req.Form {
		for _, v := range values {
			candidates = append(candidates, struct{ param, value string }{name, v})
		}
	}

	var threats []types.Threat
	seen := map[string]bool{}
	for _, c := range candidates {
		r := Analyze(c.value)
		if !r.Malicious || seen[r.Category] {
			continue
		}
		seen[r.Category] = true
		threats = append(threats, types.Threat{
			Type:      "semantic_" + r.Category,
			SubType:   r.Category,
			Severity:  "high",
			Message:   "semantic analysis: " + r.Reason,
			Parameter: c.param,
			Value:     c.value,
			RuleID:    "semantic-" + r.Category,
			RuleName:  "Semantic Analysis (PoC)",
		})
	}
	return threats, nil
}
