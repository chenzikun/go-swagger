# GoSwagger示例与能力验证

这个目录既是GoSwagger的使用示例，也是一套可执行的能力验证程序。它用一个标注了完整
swag 注解的 Gin API 覆盖GoSwagger的各项能力，逐条断言实际行为，并把结果打印成报告。

当前状态：**41 项通过，1 项上游缺陷**（详见 [FINDINGS.md](FINDINGS.md)）。

## 运行

需要 go 1.22 或更高版本。

```bash
# 执行能力验证，打印报告
go run .

# 启动服务，用浏览器看 UI
go run . -serve
# 打开 http://localhost:8081/doc/
```

`-addr` 可以换端口：`go run . -serve -addr :9000`。

## 两套依赖组合

`verify.sh` 会在两套依赖下跑同一份验证，确认GoSwagger与 Go 版本和 gin 版本无关：

| 模块文件 | 组合 | 用途 |
| --- | --- | --- |
| `go.mod` | go 1.22 + gin v1.10.1 | 项目声明的最低版本 |
| `modern.mod` | go 1.25 + gin v1.12.0 | 最新依赖，前向兼容检查 |

```bash
./verify.sh              # 两套都跑
./verify.sh baseline     # 只跑 go 1.22
./verify.sh forward      # 只跑 go 1.25
```

`forward` 会通过 `GOTOOLCHAIN` 切到 go1.25，驱动它的 `go` 必须是 1.21 以上。
若本机默认的 go 更老，用 `GO_FORWARD` 指定一个较新的：

```bash
GO_FORWARD=/opt/homebrew/opt/go/bin/go ./verify.sh forward
```

## 验证覆盖的范围

**文档生成**：从注解生成 OpenAPI 3.x、落盘到 `SwagOutputDir`、`Config` 覆盖注解中的
info、嵌套结构体生成独立 schema 并 `$ref` 引用、切片生成 `array` + `items`、
`Config.Host` 覆盖 `@host`、`servers` 是带 scheme 的绝对地址且保留 `@BasePath` 路径。

**接口描述**：query 参数带类型与 `default`、path 参数标记 `required`、header 参数保留
`Enums` 与 `default`、body 参数转成 `requestBody` 并 `$ref` 到请求模型、
`@Failure` 生成对应状态码、`multipart/form-data` 请求体是含 `file` 与 `overwrite`
的对象、`{file}` 响应用合法的 `string/binary`。

**UI 托管**：三套主题各自返回自己的 `index.html`、未知主题回退到 `UITheme`、
`app.js` 与内嵌 CSS / 字体可访问、四个文档端点别名返回同一份文档、
文档端点带 CORS 与 JSON Content-Type。

**前端兼容性**：三套主题的调试面板都兼容 OpenAPI 3 的 `schema` 字段形状，
表单类 `requestBody` 展开为 `formData` 参数（这两项决定了文件上传接口能不能用）。

**配置与文档来源**：`config.json` 下发全部前端配置项、`PersistParams` 默认为 true、
`DocJSON` > `DocPath` > `AutoGenerate` 的优先级、无文档来源时返回 404 与说明、
自定义 `BasePath`、Swagger 2.0 文档被转换为 OpenAPI 3。

**框架无关性**：Gin `Handler` 与标准 `http.Handler` 行为一致、`RegisterRoutes`
可挂到 Gin 路由组。

## 报告怎么读

`report.go` 里定义了四种结果：

- `[PASS]` / `[FAIL]` — 应当可用的能力。`FAIL` 即回归，退出码非 0。
- `[BUG]` — 已确认且暂时无法修复的缺陷，复现属于预期，不计入失败。
- `[FIXED]` — 标记为 `known` 的缺陷意外通过了，说明上游修好了，
  该把对应检查从 `r.known` 改成 `r.check`。

所以升级 swag 之后重跑这个程序，能直接看出哪些上游问题已经解决。
