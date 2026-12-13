// Package apierr 定义 toolkit 对 Agent 暴露的统一错误形态（schema v1 §1）。
package apierr

import "fmt"

// Code 冻结错误码（arena-toolkit-schema-v1.md §1）。
const (
	CodeInvalidArgument    = "invalid_argument"
	CodeUnauthorized       = "unauthorized"
	CodeForbidden          = "forbidden"
	CodeNotFound           = "not_found"
	CodeConflict           = "conflict"
	CodeQuotaExceeded      = "quota_exceeded"
	CodeUpstreamFailure    = "upstream_failure"
	CodeUnavailable        = "unavailable"
	CodeTimeout            = "timeout"
	CodeUnsupportedVersion = "unsupported_version"
	CodeJobNotFound        = "job_not_found"
)

// Error 结构化错误，序列化为 {"error":{"code","message","details"}}。
type Error struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// New 构造结构化错误。
func New(code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// WithDetails 附带结构化详情（冲突时的云端版本/哈希、超时时长、探测报告等）。
func (e *Error) WithDetails(details map[string]any) *Error {
	e.Details = details
	return e
}

// Wrap 把普通 error 转为结构化错误；已是 *Error 时原样返回。
func Wrap(err error, code, message string) *Error {
	if e, ok := err.(*Error); ok {
		return e
	}
	return &Error{Code: code, Message: message}
}

func Invalid(message string) *Error     { return New(CodeInvalidArgument, message) }
func NotFound(message string) *Error    { return New(CodeNotFound, message) }
func Unavailable(message string) *Error { return New(CodeUnavailable, message) }
func Timeout(message string) *Error     { return New(CodeTimeout, message) }
