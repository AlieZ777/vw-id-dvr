# 盯盯拍品牌接入示例

本目录仅包含 DVR 当前盯盯拍（vYou 系列）Go 品牌模块，供记录仪开发者参考和测试，不是一个可安装的 DVR 应用，不提供原厂资源、授权凭据、DVR HMI、上汽或众智途模块。

## 如何阅读

- `connection.go`：接入实际 Wi-Fi 连接、识别候选设备、通过厂商支持的认证建立会话；凭据和客户端标识由使用者在授权环境提供。
- `live.go` 与 `live_models.go`：按设备报告选择媒体入口与镜头能力。
- `recordings.go`、`recording_cover.go`、`file_delete.go`：文件列表、封面和实际对象删除。
- `camera_features.go`、`watermark.go`、`clock.go`、分辨率／时长／灵敏度文件：以设备实际能力和回读为准映射设置。
- `network_linux.go`：Linux 当前网络绑定；其他系统不能据此假定已实现相同连接能力。
- `*_test.go`：模拟回包测试。测试凭据是虚构数据，不进行真实记录仪授权或实车验收。

在仓库根目录切换到 `backend/internal/ddpai/` 后，用 Go 1.24.4 验证：

```sh
cd backend/internal/ddpai
go test ./...
go vet ./...
```

这是 vYou 的实际模块参考，不是所有品牌必须遵循的函数签名或厂商协议。其他品牌按其真实能力编写自己的同类方法，再按 DVR 已有语义映射。

示例对接应遵循 [新品牌接入指南](../../../docs/brands/接入新品牌.md) 与 [DVR 界面与品牌模块接口](../../../docs/DVR界面与模块接口.md)。只有官方支持的认证和自有／授权的设备才可测试。真实盯盯拍设备仍待实车验收，其他协议分支不自动代用。
