# RemoveContainer 测试程序

这个目录包含了一个独立的测试程序，用于测试 `RemoveContainer` 函数是否正确调用 containerd 的 CRI 接口。

## 文件说明

- `main.go`: 独立的测试程序，可以连接到真实的 containerd 进行测试
- `main_test.go`: 单元测试，使用 mock 验证函数逻辑
- `README.md`: 本说明文件

## 功能

`RemoveContainer` 函数提取自 kubeadm 的 `RemoveContainers` 逻辑，专门用于删除单个 sandbox 容器。它会：

1. **调用 StopPodSandbox**: 先停止 Pod Sandbox
2. **调用 RemovePodSandbox**: 然后删除 Pod Sandbox
3. **重试机制**: 如果失败，会重试最多 5 次

## 使用方法

### 1. 运行单元测试（Mock 测试）

```bash
cd cmd/kubeadm/app/util/runtime/test_remove_container
go test -v
```

这会运行所有的单元测试，验证：
- CRI 接口调用顺序（先 Stop 后 Remove）
- 重试逻辑
- 错误处理

### 2. 运行真实环境测试（连接到 containerd）

**⚠️ 警告：这个程序会实际删除容器，请谨慎使用！**

#### 先查看现有的容器：

```bash
crictl ps -a
```

#### 运行测试程序（dry-run 模式，不会实际删除）：

```bash
go run main.go \
  -socket unix:///run/containerd/containerd.sock \
  -sandbox-id <your-sandbox-id> \
  -dry-run=true \
  -verbose
```

#### 实际删除容器：

```bash
go run main.go \
  -socket unix:///run/containerd/containerd.sock \
  -sandbox-id <your-sandbox-id> \
  -dry-run=false \
  -verbose
```

### 3. 编译成独立程序

```bash
go build -o test-remove-container main.go
./test-remove-container -sandbox-id <sandbox-id> -dry-run=true
```

## 参数说明

- `-socket`: CRI socket 路径（默认: `/run/containerd/containerd.sock`）
- `-sandbox-id`: 要删除的 Sandbox ID（必需）
- `-dry-run`: 如果为 true，只显示将要执行的操作，不实际删除（默认: false）
- `-verbose`: 启用详细日志输出（默认: false）

## 验证 CRI 接口调用

程序会输出详细的调用信息，包括：

1. **预期的调用序列**：
   ```
   1. StopPodSandbox(ctx, runtimeService, <sandbox-id>)
   2. RemovePodSandbox(ctx, runtimeService, <sandbox-id>)
   ```

2. **实际的执行结果**：
   - 成功时会显示 "✓ Successfully stopped/removed pod sandbox"
   - 失败时会显示错误信息和重试次数

## 测试场景

### 单元测试覆盖的场景：

1. **正常流程**: 验证先调用 StopPodSandbox，再调用 RemovePodSandbox
2. **重试逻辑**: 验证 StopPodSandbox 失败后的重试机制
3. **错误处理**: 验证所有重试都失败时的错误返回
4. **接口验证**: 验证只调用了预期的 CRI 接口方法

### 真实环境测试：

1. **连接测试**: 验证能否连接到 containerd
2. **Sandbox 验证**: 验证指定的 sandbox ID 是否存在
3. **删除操作**: 实际执行删除操作并验证结果

## 注意事项

1. **权限要求**: 需要 root 权限或能够访问 containerd socket 的权限
2. **数据安全**: 删除操作不可逆，请确保在测试环境中运行
3. **容器状态**: 确保要删除的容器处于可删除状态
4. **网络连接**: 确保能够连接到 containerd socket

## 示例输出

```
=== RemoveContainer CRI Interface Test ===
CRI Socket: unix:///run/containerd/containerd.sock
Sandbox ID: abc123def456
Dry Run: false

[1/3] Connecting to CRI runtime...
✓ Connected successfully

[2/3] Verifying sandbox ID...
✓ Found sandbox: abc123def456 (State: SANDBOX_READY)

[3/3] Removing container...

--- CRI Interface Call Sequence ---
Expected call sequence:
  1. StopPodSandbox(ctx, runtimeService, abc123def456)
  2. RemovePodSandbox(ctx, runtimeService, abc123def456)
--- End of Expected Call Sequence ---

✓ Successfully stopped pod sandbox: abc123def456
✓ Successfully removed pod sandbox: abc123def456

=== Test Completed Successfully ===
Duration: 123ms

Verification:
  ✓ RemoveContainer was called
  ✓ StopPodSandbox CRI interface method was invoked
  ✓ RemovePodSandbox CRI interface method was invoked
  ✓ Container was successfully removed
```

## 故障排查

如果遇到问题：

1. **连接失败**: 检查 containerd 是否运行，socket 路径是否正确
2. **权限错误**: 确保有足够的权限访问 containerd socket
3. **Sandbox 不存在**: 使用 `crictl ps -a` 查看所有容器
4. **删除失败**: 检查容器状态，可能需要先停止容器

