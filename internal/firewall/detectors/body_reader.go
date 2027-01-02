package detectors

import (
	"bytes"
	"io"
	"net/http"
)

// FormBodyString 读取请求体（最多 1MB）并恢复 Body，供高级检测器复用（SL-51 等）。
func FormBodyString(req *http.Request) (string, error) {
	if req == nil || req.Body == nil {
		return "", nil
	}
	const maxBody = 1 << 20
	data, err := io.ReadAll(io.LimitReader(req.Body, maxBody))
	if err != nil {
		return "", err
	}
	_ = req.Body.Close()
	req.Body = io.NopCloser(bytes.NewReader(data))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	return string(data), nil
}
