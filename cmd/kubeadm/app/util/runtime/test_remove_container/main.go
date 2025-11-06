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
	"flag"
	"fmt"
	"log"
	"time"

	criapi "k8s.io/cri-api/pkg/apis"
	criclient "k8s.io/cri-client/pkg"
	"k8s.io/klog/v2"
)

const (
	// defaultTimeout 是默认的上下文超时时间
	defaultTimeout = 2 * time.Second
	// removeContainerRetry 是删除容器时的重试次数
	removeContainerRetry = 5
)

var (
	criSocket = flag.String("socket", "/run/containerd/containerd.sock", "CRI socket path (e.g., unix:///run/containerd/containerd.sock)")
	sandboxID = flag.String("sandbox-id", "", "Sandbox ID to remove (required)")
	dryRun    = flag.Bool("dry-run", false, "If true, only show what would be done without actually removing")
	verbose   = flag.Bool("verbose", false, "Enable verbose logging")
)

// RemoveContainer 删除单个 sandbox 容器
// 这个函数提取自 kubeadm 的 RemoveContainers 逻辑，专门用于单个容器的删除
func RemoveContainer(ctx context.Context, runtimeService criapi.RuntimeService, sandboxID string) error {
	var lastErr error

	for i := 0; i < removeContainerRetry; i++ {
		if i > 0 {
			log.Printf("Retry attempt %d/%d for removing container %s", i+1, removeContainerRetry, sandboxID)
		}

		// 步骤 1: 停止 Pod Sandbox
		stopCtx, stopCancel := context.WithTimeout(ctx, defaultTimeout)
		if err := runtimeService.StopPodSandbox(stopCtx, sandboxID); err != nil {
			lastErr = fmt.Errorf("failed to stop running pod %s: %w", sandboxID, err)
			stopCancel()
			log.Printf("StopPodSandbox failed: %v", err)
			time.Sleep(100 * time.Millisecond) // 短暂等待后重试
			continue
		}
		stopCancel()
		log.Printf("✓ Successfully stopped pod sandbox: %s", sandboxID)

		// 步骤 2: 删除 Pod Sandbox
		removeCtx, removeCancel := context.WithTimeout(ctx, defaultTimeout)
		if err := runtimeService.RemovePodSandbox(removeCtx, sandboxID); err != nil {
			lastErr = fmt.Errorf("failed to remove pod %s: %w", sandboxID, err)
			removeCancel()
			log.Printf("RemovePodSandbox failed: %v", err)
			time.Sleep(100 * time.Millisecond) // 短暂等待后重试
			continue
		}
		removeCancel()

		log.Printf("✓ Successfully removed pod sandbox: %s", sandboxID)
		return nil // 成功，退出重试循环
	}

	return lastErr
}

func main() {
	flag.Parse()

	if *sandboxID == "" {
		log.Fatal("Error: -sandbox-id is required")
	}

	if *verbose {
		klog.InitFlags(nil)
	}

	fmt.Println("=== RemoveContainer CRI Interface Test ===")
	fmt.Printf("CRI Socket: %s\n", *criSocket)
	fmt.Printf("Sandbox ID: %s\n", *sandboxID)
	fmt.Printf("Dry Run: %v\n", *dryRun)
	fmt.Println()

	// 连接到 CRI runtime
	fmt.Println("[1/3] Connecting to CRI runtime...")
	runtimeService, err := criclient.NewRemoteRuntimeService(*criSocket, defaultTimeout, nil, nil)
	if err != nil {
		log.Fatalf("Failed to connect to CRI runtime: %v", err)
	}
	defer runtimeService.Close()
	fmt.Println("✓ Connected successfully")
	fmt.Println()

	// 列出所有容器以验证 sandbox ID 是否存在
	fmt.Println("[2/3] Verifying sandbox ID...")
	ctx := context.Background()
	sandboxes, err := runtimeService.ListPodSandbox(ctx, nil)
	if err != nil {
		log.Fatalf("Failed to list pod sandboxes: %v", err)
	}

	found := false
	for _, sandbox := range sandboxes {
		if sandbox.Id == *sandboxID {
			found = true
			fmt.Printf("✓ Found sandbox: %s (State: %s)\n", sandbox.Id, sandbox.State)
			break
		}
	}

	if !found {
		fmt.Printf("⚠ Warning: Sandbox ID %s not found in the list of running sandboxes\n", *sandboxID)
		fmt.Println("Available sandboxes:")
		for i, sandbox := range sandboxes {
			fmt.Printf("  [%d] %s (State: %s)\n", i+1, sandbox.Id, sandbox.State)
		}
		if !*dryRun {
			log.Fatal("Cannot proceed: sandbox ID not found")
		}
	}
	fmt.Println()

	if *dryRun {
		fmt.Println("[DRY RUN] Would execute the following CRI calls:")
		fmt.Printf("  1. StopPodSandbox(ctx, runtimeService, %s)\n", *sandboxID)
		fmt.Printf("  2. RemovePodSandbox(ctx, runtimeService, %s)\n", *sandboxID)
		fmt.Println("\nTo actually remove the container, run with -dry-run=false")
		return
	}

	// 执行删除操作
	fmt.Println("[3/3] Removing container...")
	fmt.Println("\n--- CRI Interface Call Sequence ---")
	fmt.Println("Expected call sequence:")
	fmt.Printf("  1. StopPodSandbox(ctx, runtimeService, %s)\n", *sandboxID)
	fmt.Printf("  2. RemovePodSandbox(ctx, runtimeService, %s)\n", *sandboxID)
	fmt.Println("--- End of Expected Call Sequence ---\n")

	startTime := time.Now()
	err = RemoveContainer(ctx, runtimeService, *sandboxID)
	duration := time.Since(startTime)

	fmt.Println()
	if err != nil {
		log.Fatalf("✗ Failed to remove container: %v", err)
	}

	fmt.Println("=== Test Completed Successfully ===")
	fmt.Printf("Duration: %v\n", duration)
	fmt.Println()
	fmt.Println("Verification:")
	fmt.Println("  ✓ RemoveContainer was called")
	fmt.Println("  ✓ StopPodSandbox CRI interface method was invoked")
	fmt.Println("  ✓ RemovePodSandbox CRI interface method was invoked")
	fmt.Println("  ✓ Container was successfully removed")
	fmt.Println()
	fmt.Println("To verify the container was actually removed, run:")
	fmt.Printf("  crictl ps -a | grep %s\n", *sandboxID)
}
