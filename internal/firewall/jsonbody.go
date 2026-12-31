package firewall

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// attachJSONBodyToForm 将 JSON 请求体展平写入 req.Form，供各检测器按统一入口扫描。
//
// 背景：Go 的 req.ParseForm() 只解析 application/x-www-form-urlencoded，
// JSON API（现代 SPA 的主流接口形态）的 body 此前完全不参与检测，导致 JSON 体内的
// SQL 注入 / XSS payload 可绕过。此函数在引擎计算缓存键时调用（每次请求一次），
// 仅对 JSON 形态生效，并对条目数与深度设上限，防止超大 JSON 拖慢检测。
func attachJSONBodyToForm(req *http.Request, body []byte) {
	if req == nil || len(body) == 0 {
		return
	}
	ct := strings.ToLower(req.Header.Get("Content-Type"))
	trimmed := bytes.TrimSpace(body)
	looksJSON := trimmed[0] == '{' || trimmed[0] == '['
	if !looksJSON && !strings.Contains(ct, "json") {
		return
	}
	var root interface{}
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return
	}
	if req.Form == nil {
		req.Form = url.Values{}
	}
	// 防止超大 JSON 消耗过多 CPU/内存
	const maxEntries = 256
	entries := 0
	flattenJSONToForm("body", root, req.Form, 0, &entries, maxEntries)
}

func flattenJSONToForm(prefix string, v interface{}, out url.Values, depth int, entries *int, maxEntries int) {
	if depth > 8 || *entries >= maxEntries {
		return
	}
	switch t := v.(type) {
	case map[string]interface{}:
		for k, val := range t {
			if *entries >= maxEntries {
				return
			}
			// 原型污染类危险键同时作为值登记，供 owasp-a04 规则匹配
			switch strings.ToLower(k) {
			case "__proto__", "prototype", "constructor":
				out.Add(prefix+"."+k, k)
				*entries++
			}
			flattenJSONToForm(prefix+"."+k, val, out, depth+1, entries, maxEntries)
		}
	case []interface{}:
		for i, val := range t {
			if *entries >= maxEntries {
				return
			}
			flattenJSONToForm(prefix+"["+strconv.Itoa(i)+"]", val, out, depth+1, entries, maxEntries)
		}
	case string:
		out.Add(prefix, t)
		*entries++
	case float64:
		out.Add(prefix, strconv.FormatFloat(t, 'f', -1, 64))
		*entries++
	case bool:
		out.Add(prefix, strconv.FormatBool(t))
		*entries++
	}
}
