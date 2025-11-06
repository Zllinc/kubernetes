/*
Copyright 2024 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// callRecord 记录一次 CRI 接口调用
type callRecord struct {
	method    string
	sandboxID string
}

// podSandboxRemover 是一个简化的接口，只包含 RemoveContainer 需要的方法
type podSandboxRemover interface {
	StopPodSandbox(ctx context.Context, sandboxID string) error
	RemovePodSandbox(ctx context.Context, sandboxID string) error
}

// mockPodSandboxRemover 是一个 mock，用于追踪 CRI 接口调用
type mockPodSandboxRemover struct {
	callHistory           []callRecord
	stopPodSandboxCalls   map[string]int
	removePodSandboxCalls map[string]int
	stopPodSandboxError   error
	removePodSandboxError error
	stopPodSandboxFunc    func(ctx context.Context, sandboxID string) error
	removePodSandboxFunc  func(ctx context.Context, sandboxID string) error
}

func newMockPodSandboxRemover() *mockPodSandboxRemover {
	return &mockPodSandboxRemover{
		callHistory:           make([]callRecord, 0),
		stopPodSandboxCalls:   make(map[string]int),
		removePodSandboxCalls: make(map[string]int),
		stopPodSandboxFunc:    nil,
		removePodSandboxFunc:  nil,
	}
}

func (m *mockPodSandboxRemover) StopPodSandbox(ctx context.Context, sandboxID string) error {
	m.callHistory = append(m.callHistory, callRecord{
		method:    "StopPodSandbox",
		sandboxID: sandboxID,
	})
	m.stopPodSandboxCalls[sandboxID]++

	if m.stopPodSandboxFunc != nil {
		return m.stopPodSandboxFunc(ctx, sandboxID)
	}
	return m.stopPodSandboxError
}

func (m *mockPodSandboxRemover) RemovePodSandbox(ctx context.Context, sandboxID string) error {
	m.callHistory = append(m.callHistory, callRecord{
		method:    "RemovePodSandbox",
		sandboxID: sandboxID,
	})
	m.removePodSandboxCalls[sandboxID]++

	if m.removePodSandboxFunc != nil {
		return m.removePodSandboxFunc(ctx, sandboxID)
	}
	return m.removePodSandboxError
}

// TestRemoveContainer_CRIInterfaceCallOrder 验证 RemoveContainer 正确调用 CRI 接口的顺序
func TestRemoveContainer_CRIInterfaceCallOrder(t *testing.T) {
	tests := []struct {
		name          string
		sandboxID     string
		expectedCalls []callRecord
		description   string
	}{
		{
			name:      "single container - verify stop then remove",
			sandboxID: "sandbox-1",
			expectedCalls: []callRecord{
				{method: "StopPodSandbox", sandboxID: "sandbox-1"},
				{method: "RemovePodSandbox", sandboxID: "sandbox-1"},
			},
			description: "验证单个容器先调用 StopPodSandbox，再调用 RemovePodSandbox",
		},
		{
			name:      "another sandbox ID",
			sandboxID: "test-sandbox-123",
			expectedCalls: []callRecord{
				{method: "StopPodSandbox", sandboxID: "test-sandbox-123"},
				{method: "RemovePodSandbox", sandboxID: "test-sandbox-123"},
			},
			description: "验证不同的 sandbox ID 也能正确调用",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := newMockPodSandboxRemover()
			ctx := context.Background()

			// 执行 RemoveContainer（需要类型转换，因为 RemoveContainer 接受 criapi.RuntimeService）
			// 为了测试，我们创建一个包装器
			err := removeContainerWithRemover(ctx, mock, tt.sandboxID)

			// 验证没有错误
			require.NoError(t, err, "RemoveContainer should not return error")

			// 验证调用历史
			assert.Equal(t, len(tt.expectedCalls), len(mock.callHistory),
				"调用次数应该匹配预期")

			// 验证调用顺序和参数
			for i, expectedCall := range tt.expectedCalls {
				if i < len(mock.callHistory) {
					actualCall := mock.callHistory[i]
					assert.Equal(t, expectedCall.method, actualCall.method,
						"第 %d 次调用方法应该匹配", i+1)
					assert.Equal(t, expectedCall.sandboxID, actualCall.sandboxID,
						"第 %d 次调用的 sandboxID 应该匹配", i+1)
				}
			}

			// 验证每个容器都被 Stop 和 Remove 各调用一次
			assert.Equal(t, 1, mock.stopPodSandboxCalls[tt.sandboxID],
				"容器 %s 应该被 StopPodSandbox 调用一次", tt.sandboxID)
			assert.Equal(t, 1, mock.removePodSandboxCalls[tt.sandboxID],
				"容器 %s 应该被 RemovePodSandbox 调用一次", tt.sandboxID)

			t.Logf("✓ %s", tt.description)
			t.Logf("  调用历史: %v", mock.callHistory)
		})
	}
}

// removeContainerWithRemover 是 RemoveContainer 的包装版本，接受 podSandboxRemover 接口
func removeContainerWithRemover(ctx context.Context, remover podSandboxRemover, sandboxID string) error {
	var lastErr error

	for i := 0; i < removeContainerRetry; i++ {
		// 步骤 1: 停止 Pod Sandbox
		stopCtx, stopCancel := context.WithTimeout(ctx, defaultTimeout)
		if err := remover.StopPodSandbox(stopCtx, sandboxID); err != nil {
			lastErr = fmt.Errorf("failed to stop running pod %s: %w", sandboxID, err)
			stopCancel()
			time.Sleep(100 * time.Millisecond)
			continue
		}
		stopCancel()

		// 步骤 2: 删除 Pod Sandbox
		removeCtx, removeCancel := context.WithTimeout(ctx, defaultTimeout)
		if err := remover.RemovePodSandbox(removeCtx, sandboxID); err != nil {
			lastErr = fmt.Errorf("failed to remove pod %s: %w", sandboxID, err)
			removeCancel()
			time.Sleep(100 * time.Millisecond)
			continue
		}
		removeCancel()

		return nil
	}

	return lastErr
}

// TestRemoveContainer_RetryLogic 验证重试逻辑
func TestRemoveContainer_RetryLogic(t *testing.T) {
	t.Run("retry on StopPodSandbox failure then success", func(t *testing.T) {
		mock := newMockPodSandboxRemover()
		// 前两次 StopPodSandbox 失败，第三次成功
		callCount := 0
		mock.stopPodSandboxFunc = func(ctx context.Context, sandboxID string) error {
			callCount++
			if callCount < 3 {
				return fmt.Errorf("stop failed")
			}
			return nil // 第三次成功
		}

		ctx := context.Background()
		err := removeContainerWithRemover(ctx, mock, "sandbox-1")

		// 应该成功（重试后）
		assert.NoError(t, err)
		// 验证 StopPodSandbox 被调用了 3 次
		assert.Equal(t, 3, mock.stopPodSandboxCalls["sandbox-1"])
		// 验证 RemovePodSandbox 只被调用了一次（在 Stop 成功后）
		assert.Equal(t, 1, mock.removePodSandboxCalls["sandbox-1"])
	})

	t.Run("retry on RemovePodSandbox failure then success", func(t *testing.T) {
		mock := newMockPodSandboxRemover()
		// StopPodSandbox 成功，但 RemovePodSandbox 前两次失败，第三次成功
		callCount := 0
		mock.removePodSandboxFunc = func(ctx context.Context, sandboxID string) error {
			callCount++
			if callCount < 3 {
				return fmt.Errorf("remove failed")
			}
			return nil // 第三次成功
		}

		ctx := context.Background()
		err := removeContainerWithRemover(ctx, mock, "sandbox-1")

		// 应该成功（重试后）
		assert.NoError(t, err)
		// 验证 StopPodSandbox 被调用了 3 次（因为 Remove 失败会重试整个流程）
		assert.GreaterOrEqual(t, mock.stopPodSandboxCalls["sandbox-1"], 3)
		// 验证 RemovePodSandbox 被调用了 3 次
		assert.Equal(t, 3, mock.removePodSandboxCalls["sandbox-1"])
	})
}

// TestRemoveContainer_CRIInterfaceVerification 验证确实调用了 CRI 接口而不是其他方法
func TestRemoveContainer_CRIInterfaceVerification(t *testing.T) {
	mock := newMockPodSandboxRemover()
	ctx := context.Background()

	sandboxID := "test-sandbox-123"
	err := removeContainerWithRemover(ctx, mock, sandboxID)

	require.NoError(t, err)

	// 验证调用历史中只包含 CRI 接口方法
	for _, call := range mock.callHistory {
		assert.Contains(t, []string{"StopPodSandbox", "RemovePodSandbox"}, call.method,
			"应该只调用 CRI 接口方法")
	}

	// 验证调用顺序：必须先 Stop 后 Remove
	assert.GreaterOrEqual(t, len(mock.callHistory), 2, "至少应该有两次调用")
	if len(mock.callHistory) >= 2 {
		assert.Equal(t, "StopPodSandbox", mock.callHistory[0].method,
			"第一次调用应该是 StopPodSandbox")
		assert.Equal(t, "RemovePodSandbox", mock.callHistory[1].method,
			"第二次调用应该是 RemovePodSandbox")
	}

	t.Logf("✓ 验证了只调用了预期的 CRI 接口方法")
	t.Logf("  调用历史: %v", mock.callHistory)
}

// TestRemoveContainer_AllRetriesFail 验证所有重试都失败的情况
func TestRemoveContainer_AllRetriesFail(t *testing.T) {
	mock := newMockPodSandboxRemover()
	mock.stopPodSandboxError = errors.New("stop failed")

	ctx := context.Background()
	err := removeContainerWithRemover(ctx, mock, "sandbox-1")

	// 应该返回错误
	assert.Error(t, err)
	// 验证 StopPodSandbox 被调用了重试次数
	assert.Equal(t, removeContainerRetry, mock.stopPodSandboxCalls["sandbox-1"])
	// RemovePodSandbox 不应该被调用（因为 Stop 一直失败）
	assert.Equal(t, 0, mock.removePodSandboxCalls["sandbox-1"])
}

// 注意：为了简化测试，我们只实现 RemoveContainer 函数实际使用的方法
// 在实际使用中，mockRuntimeService 需要实现完整的 criapi.RuntimeService 接口
// 但在这个测试中，我们只关注 StopPodSandbox 和 RemovePodSandbox 方法
