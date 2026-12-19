package scheduler

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	rt "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/workflow"
)

// ReadOnlyHTTP is deliberately narrower than arbitrary replay_safe declarations.
func ReadOnlyHTTP(n workflow.Node) bool {
	return n.Type == workflow.NodeTypeHTTP && (n.Method == "" || strings.EqualFold(n.Method, "GET") || strings.EqualFold(n.Method, "HEAD"))
}
func canRetry(n workflow.Node, runID string) bool {
	return ReadOnlyHTTP(n) || n.Type == workflow.NodeTypeLLM || workflow.IsDataNode(n.Type) || (n.Type == workflow.NodeTypeHTTP && runID != "" && n.ExecutionPolicy == workflow.ExecutionPolicyIdempotent && n.IdempotencyHeader != "")
}

func retryDelay(base time.Duration, attempt int) time.Duration {
	if base <= 0 {
		base = 100 * time.Millisecond
	}
	const capDelay = maxRetryDelay
	base = min(base, capDelay)
	for i := 1; i < attempt && base < capDelay; i++ {
		base = min(base*2, capDelay)
	}
	return base - base/4 + time.Duration(rand.Int64N(int64(base/4)+1))
}

func Diagnose(err error, n workflow.Node, runID string) *rt.Diagnostic {
	if err == nil {
		return nil
	}
	d := &rt.Diagnostic{}
	set := func(code, stage, msg, hint string, temporary bool) *rt.Diagnostic {
		d.Code = code
		d.Stage = stage
		d.Message = msg
		d.Hint = hint
		d.Retryable = temporary && canRetry(n, runID)
		return d
	}
	var issues workflow.ValidationErrors
	if errors.As(err, &issues) && len(issues) > 0 {
		switch issues[0].Code {
		case workflow.CodeUnknownDependency, workflow.CodeDuplicateDependency:
			return set("DEPENDENCY", "validate", "上游依赖无效", "检查节点标识与重复连线", false)
		}
	}
	var status executor.HTTPStatusError
	var dns *net.DNSError
	var u *url.Error
	var network net.Error
	msg := err.Error()
	switch {
	case errors.Is(err, ErrCheckpoint):
		return set("PERSISTENCE", "checkpoint", "检查点写入失败", "核对存储健康状态与恢复计划", false)
	case errors.Is(err, ErrTaskPanic):
		return set("INTERNAL", "execute", "节点执行异常", "使用运行编号核对服务日志", false)
	case errors.Is(err, context.Canceled):
		return set("CANCELLED", "cancel", "执行已取消", "检查取消来源", false)
	case errors.Is(err, ErrSchedulerStalled), errors.Is(err, dag.ErrCycleDetected), strings.Contains(msg, "missing branch decision"):
		return set("DEPENDENCY", "schedule", "依赖未满足", "检查连线与分支决策", false)
	case errors.Is(err, errBinding), errors.Is(err, workflow.ErrInvalidInput):
		return set("INPUT_BINDING", "bind", "输入绑定失败", "检查输入变量与直接上游字段", false)
	case errors.Is(err, workflow.ErrInvalidDefinition):
		return set("VALIDATION", "validate", "工作流定义无效", "检查节点参数与输入类型", false)
	case errors.As(err, &status):
		d.HTTPStatus = status.StatusCode
		switch status.StatusCode {
		case 401, 403:
			return set("AUTH", "request", "上游拒绝授权", "检查访问权限与凭据", false)
		case 429:
			return set("RATE_LIMIT", "request", "上游限流", "等待配额恢复或降低并发", executor.IsRetryable(err))
		}
		return set("HTTP_STATUS", "request", "上游返回异常状态", "检查目标资源、请求参数和上游状态", status.StatusCode >= 500 && executor.IsRetryable(err))
	case strings.Contains(msg, "trusted_dns_timeout"), strings.Contains(msg, "trusted_dns_failed"), strings.Contains(msg, "trusted_dns_empty"):
		return set("DNS", "resolve", "可信 DNS 解析失败", "检查 TUN 分流和可信 DNS 服务", ReadOnlyHTTP(n))
	case strings.Contains(msg, "outside the allowed public network range"), strings.Contains(msg, "fake_ip_"), strings.Contains(msg, "trusted_dns_blocked"):
		return set("SECURITY", "network_policy", "网络策略拒绝访问", "检查目标公网地址、Fake-IP 与代理分流", false)
	case errors.As(err, &dns):
		return set("DNS", "resolve", "域名解析失败", "检查域名和 DNS 服务", ReadOnlyHTTP(n) && !dns.IsNotFound)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return set("TIMEOUT", "execute", "节点执行超时", "检查节点超时和上游延迟", ReadOnlyHTTP(n))
	case errors.As(err, &u), errors.As(err, &network):
		return set("NETWORK", "connect", "上游连接失败", "检查网络与证书配置", ReadOnlyHTTP(n) && network != nil && network.Temporary())
	case strings.Contains(msg, "quota"):
		return set("RATE_LIMIT", "admission", "模型配额不足", "检查配额和输入长度", false)
	case n.Type == workflow.NodeTypeLLM:
		return set("MODEL", "generate", "模型调用失败", "检查模型、服务状态和额度", executor.IsRetryable(err))
	case workflow.IsDataNode(n.Type):
		return set("DATA", "transform", "数据处理失败", "检查字段路径与数据类型", false)
	default:
		return set("INTERNAL", "execute", "执行未完成", "根据运行编号核对服务日志", executor.IsRetryable(err))
	}
}
func triggerFor(prior int) rt.AttemptTrigger {
	if prior == 0 {
		return rt.AttemptInitial
	}
	return rt.AttemptRetry
}

var errBinding = errors.New("input binding failed")

const maxRetryDelay = 30 * time.Second

func retryPlan(n workflow.Node, err error, d *rt.Diagnostic, count int, deadline time.Time) (time.Duration, bool) {
	if !d.Retryable {
		return 0, false
	}
	limit := maxAttempts(n.Retry.MaxAttempts)
	unavailable := n.Type == workflow.NodeTypeHTTP && d.HTTPStatus == 503
	if unavailable && n.Retry.MaxAttempts == 0 {
		limit = 3
	}
	if count >= limit {
		if unavailable {
			d.Message = fmt.Sprintf("上游服务暂不可用，已达到尝试上限（%d 次）", limit)
		}
		return 0, false
	}
	delay := retryDelay(n.Retry.Backoff, count)
	if unavailable {
		var status executor.HTTPStatusError
		if errors.As(err, &status) {
			delay = min(maxRetryDelay, max(delay, status.RetryAfter))
		}
		if !deadline.IsZero() && time.Until(deadline) <= delay {
			d.Message = "上游服务暂不可用，剩余时间不足以再次重试"
			return 0, false
		}
	}
	return delay, true
}
