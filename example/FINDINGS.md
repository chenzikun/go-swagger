# 青锋能力核查报告

用 `example/` 下的验证程序逐项核对青锋的文档生成与 UI 托管能力，共 42 项检查：
**41 项通过，1 项确认为上游缺陷**。

本文档记录了核查过程中发现的问题、修复方式，以及一个无法在青锋侧修复的上游限制。

运行方式见 [README.md](README.md)。

---

## 一、版本一致性

原先的 `go.mod` 有一处自相矛盾：

```
go 1.20                        // 声明支持 go 1.20
github.com/gin-gonic/gin v1.12.0   // 但这个版本要求 go 1.25
```

`gin v1.12.0` 的 `go.mod` 写的是 `go 1.25.0`，还会传递引入 `quic-go`、`goccy/go-yaml`
等要求 go 1.24+ 的模块。用 go 1.20 构建会在 `cmp`、`iter`、`log/slog`、`maps`、
`slices`、`math/rand/v2`、`crypto/sha3` 等标准库包上报 "package is not in GOROOT"。
`go.sum` 里当时还只有 `gin v1.9.1` 的条目，说明这个组合从未被真正构建过。

### 现在的版本组合

```
go 1.22
github.com/gin-gonic/gin v1.10.1
github.com/swaggo/swag/v2 v2.0.0-rc5
```

选 go 1.22 的依据是各依赖的最低 go 版本要求：

| 依赖 | 版本 | go.mod 里的 go 指令 |
| --- | --- | --- |
| gin | v1.9.1 / v1.10.0 / v1.10.1 | go 1.20 |
| gin | v1.11.0 | go 1.23.0 |
| gin | v1.12.0 | go 1.25.0 |
| swag/v2 | v2.0.0-rc5 | go 1.18 |

`gin v1.10.1` 是最后一个只要求 go 1.20 的版本，`swag/v2` 只要求 go 1.18，
所以 go 1.22 足够覆盖，且比原来的组合都更新。不需要任何工具链下载。

`example/` 同时保留了 `modern.mod`（go 1.25 + gin v1.12.0）作为前向兼容检查，
两套组合下 41 项检查结果完全一致，说明青锋本身与 Go 版本和 gin 版本无关。

---

## 二、已修复的问题

### 1. `Config.Host` 是死字段

`Config.Host` 定义了、文档里写了，但 `generateSpec` 从来没把它传给生成器，
`generatorConfig.Host` 字段自始至终是空字符串。配了也不生效。

**修复**：`generateSpec` 传入 `cfg.Host`，由 `normalizeSpec` 覆盖 `servers[0].url`
的 host 部分，同时保留 `@BasePath` 注解带来的路径部分。

注意 `Config.BasePath` 是**文档路由前缀**（默认 `/doc`），不是 API 的 base path，
不能拿它去拼 `servers`。

### 2. `servers[].url` 不是合法的绝对地址

生成器把 `@host` 和 `@BasePath` 直接拼成 `localhost:8081/api/v2`，缺少 scheme。
前端拿它当 `baseUrl` 发请求会失败。

**修复**：`normalizeSpec` 补全 scheme，本地地址（localhost / 127.0.0.1 / ::1 /
0.0.0.0）用 `http://`，其余用 `https://`。

### 3. Swagger 2.0 转换从未被调用

库里有完整的 `convertSwagger2ToOpenAPI3` 实现，但没有任何地方调用它。
通过 `DocJSON` / `DocPath` 传入 Swagger 2.0 文档时会原样透传给前端。
而前端主要按 OpenAPI 3 的形状读取数据，导致老文档显示不全。

**修复**：`HTTPHandler` 在拿到文档后用 `detectSpecFormat` 判断格式，
是 Swagger 2.0 就转成 OpenAPI 3 再交给前端。转换覆盖 `definitions` →
`components.schemas`、`host`/`basePath`/`schemes` → `servers`、
`in: body` 参数 → `requestBody`。

### 4. 前端调试面板只认 Swagger 2.0 的字段形状

Swagger 2.0 把 `type` / `enum` / `default` 直接放在参数对象上，OpenAPI 3 移到了
`schema` 之下。调试面板（`renderDebugPanel`）只读前者：

```js
const paramType = p.type || 'string';          // OpenAPI 3 下永远是 'string'
const isFileParam = p.in === 'formData' && ...  // OpenAPI 3 里没有 in: formData
```

后果是 OpenAPI 3 文档下所有参数类型都显示成 `string`（`page`、`size` 明明是
`integer`），枚举下拉和默认值失效，文件上传框永远不渲染。

**修复**：三套主题的 `app.js` 统一加上 `schema` 回退：

```js
const paramSchema = p.schema || {};
const paramType = p.type || paramSchema.type || 'string';
const paramEnum = p.enum || paramSchema.enum;
const paramDefault = p.default !== undefined ? p.default : paramSchema.default;
const isFileParam = (p.in === 'formData' && p.type === 'file')
    || paramType === 'file' || paramSchema.format === 'binary';
```

### 5. 表单与文件上传接口在前端完全不可用

OpenAPI 3 把表单字段从 `in: formData` 参数移到了 `requestBody` 的
`multipart/form-data` 下，而前端只处理 `requestBody.content['application/json']`。
文件上传接口的表现是：参数表格显示"无请求参数"，调试面板显示"无结构化字段"，
既看不到字段也没法上传。

**修复**：新增 `formParamsFromRequestBody()`，把表单类 `requestBody` 展开成
`in: 'formData'` 的参数，接进参数表格和调试面板。这样复用了已有的文件输入渲染和
`FormData` 发送逻辑，不需要重写发送路径。同时让 JSON 请求体区块不再被表单类
`requestBody` 触发。

参数表格的类型列现在带上 `format`，`string (binary)` 才能和普通 `string` 区分开。

### 6. `type: "file"` 不是合法的 OpenAPI 3 类型

`@Success 200 {file} file` 和 `@Param file formData file` 都会生成
`"type": "file"`。OpenAPI 3 没有这个类型，二进制内容应该用
`type: string` + `format: binary`。第三方工具（codegen、校验器）会直接报错。

**修复**：`normalizeSpec` 递归把 `type: "file"` 替换成 `string` / `binary`。

### 7. 表单 requestBody 结构不合规

swag rc5 把 formData 参数塞进 `application/x-www-form-urlencoded` 的 `oneOf`
列表里（`oneOf` 表示"满足其中之一"，语义完全不对，应该是一个对象的多个属性），
同时留一个空的 `multipart/form-data: {type: object}`。

修复前：

```json
{
  "application/x-www-form-urlencoded": {
    "schema": {"oneOf": [
      {"title": "file", "type": "file"},
      {"title": "overwrite", "type": "boolean", "default": false}
    ]}
  },
  "multipart/form-data": {"schema": {"type": "object"}}
}
```

修复后：

```json
{
  "multipart/form-data": {
    "schema": {
      "type": "object",
      "properties": {
        "file": {"type": "string", "format": "binary"},
        "overwrite": {"type": "boolean", "default": false}
      }
    }
  }
}
```

含文件字段的表单会归到 `multipart/form-data`（`x-www-form-urlencoded` 传不了文件）。

### 8. requestBody 被包进无意义的 `oneOf`

swag rc5 会把 body 参数的 schema 包成
`oneOf: [{type: object}, {$ref: "..."}]`。那个 `{type: object}` 是没有任何约束的
占位成员，留着等于声明"任意对象都合法"，校验形同虚设。

**修复**：`normalizeSpec` 在 `oneOf` 只剩一个有效成员时拆掉外层包装，
提升为该成员本身，并保留 `description` 等兄弟字段。

### 9. 落盘文档与 HTTP 端点返回的文档不一致

修正逻辑原本只作用于内存中的文档，`docs/swagger.json` 落盘的仍是生成器原始输出。
提交 `docs/` 到仓库、或拿这个文件做客户端代码生成的人会拿到不合规的版本。

**修复**：修正后回写 `docs/swagger.json`，保证落盘与 HTTP 端点是同一份。

---

## 三、无法在青锋侧修复的上游缺陷

### `Envelope{data=X}` 泛型组合丢失内部类型

`example/main.go` 里三个接口分别声明：

```go
// @Success 200 {object} Envelope{data=[]Article}
// @Success 201 {object} Envelope{data=Article}
// @Success 200 {object} Envelope{data=ImportResult}
```

swag v2 用**字段名**给组合出来的 schema 命名，于是三者都叫 `data`，
在 `components.schemas` 里互相覆盖，只留下最后解析到的 `main.ImportResult`。
各响应的 `properties.data` 是空 schema `{}`，内部类型在生成阶段就已丢失。

这个信息在生成器的输出里已经不存在了，后处理无法还原——除非青锋自己重新解析
一遍源码注解，那等于重写 swag。**rc4 和 rc5 都是这个行为。**

**能做的是不让文档谎报类型。** 原本每个响应都带一个
`allOf: [{$ref: "#/components/schemas/data"}]`，而那个 `data` 实际指向
`main.ImportResult`——文章列表接口因此声称自己返回 `ImportResult`。
现在 `normalizeSpec` 会识别这类名称碰撞（组合 schema 名不含包名前缀，
正常的是 `main.Article`），移除误导性的 `allOf` 引用，并在启动时告警：

```
[QingFeng] 警告: 泛型组合 schema 名称碰撞 [data]，生成器无法区分各响应的内部类型，
已移除误导性引用。建议改用具名响应类型（如 ArticleListResponse）替代 Envelope{data=X}
```

`data` 保持未知（`{}`）比谎称是 `ImportResult` 要好。

**绕开办法**：为每种响应定义具名类型，不用泛型组合语法。

```go
type ArticleListResponse struct {
    Code    int       `json:"code"`
    Message string    `json:"message"`
    Data    []Article `json:"data"`
}
// @Success 200 {object} ArticleListResponse
```

### 附带发现：formData 字段的 `required` 和 `description` 也会丢

`@Param file formData file true "CSV 文件"` 里的 `true`（必填）和字段说明都没进
schema。各字段的 description 被拼成一整条 requestBody description
（`"CSV 文件 | 覆盖同名文章"`），无法可靠地拆回各字段——按 `" | "` 分割的话，
description 本身含 `|` 就会错位。所以没做恢复，只在此记录。

---

## 四、rc4 与 rc5 的对比

升级 swag 之前做过实测对比，结论是 rc5 更适合作为后处理的基础：

| 行为 | rc4 | rc5 |
| --- | --- | --- |
| 泛型组合内部类型 | 丢失 | 丢失（无变化） |
| formData 的 file 参数 | **完全丢弃** | 保留，但结构错误 |
| `{file}` 响应 | `type: file`，且混入多余的 `application/json` | `type: file`，媒体类型正确 |
| body 的 requestBody | 干净的 `$ref` | 包进 `oneOf` 占位 |

rc4 把 `file` 参数彻底丢了，后处理无从下手；rc5 虽然结构错得更花哨，但信息是全的，
可以修正回来。rc5 在 requestBody 上的退化则由 `oneOf` 拆包解决。

---

## 五、改动清单

| 文件 | 改动 |
| --- | --- |
| `go.mod` | go 1.22，gin v1.10.1，swag/v2 rc5 |
| `spec_normalize.go` | 新增。scheme 补全、`Config.Host` 生效、`oneOf` 拆包、formData 转 multipart、`type: file` 转 `string/binary`、碰撞 schema 引用清理 |
| `generator.go` | 传入 `Config.Host`；接上 `normalizeSpec`；修正后回写落盘文档 |
| `qingfeng.go` | 接上 Swagger 2.0 → OpenAPI 3 转换 |
| `ui/{default,minimal,modern}/app.js` | 参数字段的 `schema` 回退；表单类 requestBody 展开为 formData 参数；类型列显示 format |
| `example/` | 替换为能力验证程序（`main.go` + `verify.go` + `report.go`） |

改动前 `example/` 下还有 `main_chi.go`、`main_echo.go`、`main_fiber.go`、
`main_http.go` 四个框架集成示例，按"只保留一个示例目录"的方案一并删除了。
它们依赖的机制（`HTTPHandler` 返回标准 `http.Handler`）由验证程序的
"框架无关性"一节覆盖。如果需要保留这些示例，从 git 历史里恢复即可。
