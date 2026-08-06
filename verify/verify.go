package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"

	goswagger "github.com/chenzikun/go-swagger"
	"github.com/gin-gonic/gin"
)

// runVerification 依次验证GoSwagger的文档生成与 UI 托管能力，返回是否全部通过。
//
// 检查分三类：
//   - PASS/FAIL：当前可用的能力，作为回归基线
//   - BUG：已确认存在的缺陷，复现成功记为 BUG，不计入失败
//   - FIXED：BUG 检查意外通过，说明缺陷已修复，应把该检查升级为 PASS/FAIL
func runVerification(out io.Writer) bool {
	if _, err := os.Stat("main.go"); err != nil {
		fmt.Fprintln(out, "请在 verify 目录下运行（内置生成器需要读取当前目录的源码）")
		return false
	}

	r := &report{w: out}

	// 生成一次即复用：HTTPHandler 在构造时就会跑内置生成器
	handler := goswagger.HTTPHandler(docConfig())
	spec, err := fetchSpec(handler, "/doc/openapi.json")
	if err != nil {
		fmt.Fprintln(out, "内置生成器未产出可解析的文档:", err)
		return false
	}

	r.section("一、内置生成器（零外部依赖，无需 swag CLI）")
	checkGeneration(r, spec)

	r.section("二、文档细节：参数、请求体与响应")
	checkOperations(r, spec)

	r.section("三、UI 托管与静态资源")
	checkUI(r, handler)

	r.section("四、前端对 OpenAPI 3 的兼容性")
	checkFrontend(r, handler)

	r.section("五、配置下发与文档来源优先级")
	checkConfigAndSources(r, spec)

	r.section("六、框架无关性")
	checkFrameworkAgnostic(r, spec)

	return r.summarize()
}

func checkGeneration(r *report, spec map[string]interface{}) {
	r.check("AutoGenerate 从注解生成 OpenAPI 3.x 文档", func() error {
		v, _ := spec["openapi"].(string)
		if !strings.HasPrefix(v, "3.") {
			return fmt.Errorf("openapi 字段为 %q，期望 3.x", v)
		}
		return nil
	})

	r.check("生成结果落盘到 SwagOutputDir", func() error {
		// swag v2 即使生成 OpenAPI 3 也写成 swagger.json，库内做了回退
		if _, err := os.Stat(filepath.Join("docs", "swagger.json")); err != nil {
			return err
		}
		return nil
	})

	r.check("落盘文档与 HTTP 端点返回的是同一份修正后文档", func() error {
		// 落盘的若是生成器原始输出，提交 docs/ 或用它做代码生成的人会拿到不合规文档
		data, err := os.ReadFile(filepath.Join("docs", "swagger.json"))
		if err != nil {
			return err
		}
		var onDisk map[string]interface{}
		if err := json.Unmarshal(data, &onDisk); err != nil {
			return err
		}
		if _, err := object(onDisk, "paths", "/articles/import", "post", "requestBody",
			"content", "multipart/form-data", "schema", "properties", "file"); err != nil {
			return fmt.Errorf("落盘文档未经修正: %v", err)
		}
		return nil
	})

	r.check("Config 的 Title/Description/Version 覆盖注解中的 info", func() error {
		cfg := docConfig()
		info, err := object(spec, "info")
		if err != nil {
			return err
		}
		for key, want := range map[string]string{
			"title":       cfg.Title,
			"description": cfg.Description,
			"version":     cfg.Version,
		} {
			if got, _ := info[key].(string); got != want {
				return fmt.Errorf("info.%s = %q，期望 %q", key, got, want)
			}
		}
		return nil
	})

	r.check("6 个 handler 全部出现在 4 条路径下", func() error {
		paths, err := object(spec, "paths")
		if err != nil {
			return err
		}
		want := map[string][]string{
			"/articles":        {"get", "post"},
			"/articles/{id}":   {"get", "delete"},
			"/articles/import": {"post"},
			"/articles/export": {"get"},
		}
		if len(paths) != len(want) {
			return fmt.Errorf("共 %d 条路径，期望 %d 条", len(paths), len(want))
		}
		for path, methods := range want {
			ops, err := object(paths, path)
			if err != nil {
				return err
			}
			for _, m := range methods {
				if _, ok := ops[m]; !ok {
					return fmt.Errorf("%s 缺少 %s 操作", path, strings.ToUpper(m))
				}
			}
		}
		return nil
	})

	r.check("嵌套结构体生成独立 schema 并以 $ref 引用", func() error {
		schemas, err := object(spec, "components", "schemas")
		if err != nil {
			return err
		}
		for _, name := range []string{"main.Article", "main.Author", "main.CreateArticleRequest", "main.Envelope", "main.ImportResult"} {
			if _, ok := schemas[name]; !ok {
				return fmt.Errorf("缺少 schema %s", name)
			}
		}
		ref, err := text(schemas, "main.Article", "properties", "author", "$ref")
		if err != nil {
			return err
		}
		if ref != "#/components/schemas/main.Author" {
			return fmt.Errorf("Article.author 的 $ref 为 %q", ref)
		}
		return nil
	})

	r.check("切片字段生成 array + items", func() error {
		tags, err := object(spec, "components", "schemas", "main.Article", "properties", "tags")
		if err != nil {
			return err
		}
		if tags["type"] != "array" {
			return fmt.Errorf("tags.type = %v，期望 array", tags["type"])
		}
		items, err := object(tags, "items")
		if err != nil {
			return err
		}
		if items["type"] != "string" {
			return fmt.Errorf("tags.items.type = %v，期望 string", items["type"])
		}
		return nil
	})

	r.check("Config.Host 覆盖 @host 注解写入 servers", func() error {
		servers, ok := spec["servers"].([]interface{})
		if !ok || len(servers) == 0 {
			return fmt.Errorf("spec 中没有 servers")
		}
		first, _ := servers[0].(map[string]interface{})
		url, _ := first["url"].(string)
		if !strings.Contains(url, docConfig().Host) {
			return fmt.Errorf("servers[0].url = %q，不含 Config.Host %q", url, docConfig().Host)
		}
		return nil
	})

	r.check("servers 的 url 是带 scheme 的绝对地址", func() error {
		servers, _ := spec["servers"].([]interface{})
		if len(servers) == 0 {
			return fmt.Errorf("spec 中没有 servers")
		}
		first, _ := servers[0].(map[string]interface{})
		url, _ := first["url"].(string)
		if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			return fmt.Errorf("servers[0].url = %q，缺少 scheme", url)
		}
		return nil
	})

	r.check("servers 的 url 保留 @BasePath 的路径部分", func() error {
		servers, _ := spec["servers"].([]interface{})
		if len(servers) == 0 {
			return fmt.Errorf("spec 中没有 servers")
		}
		first, _ := servers[0].(map[string]interface{})
		url, _ := first["url"].(string)
		if !strings.HasSuffix(url, "/api/v2") {
			return fmt.Errorf("servers[0].url = %q，未保留 @BasePath /api/v2", url)
		}
		return nil
	})
}

func checkOperations(r *report, spec map[string]interface{}) {
	r.check("query 参数带类型与 default", func() error {
		params, err := parameters(spec, "/articles", "get")
		if err != nil {
			return err
		}
		page, ok := params["page"]
		if !ok {
			return fmt.Errorf("缺少 page 参数")
		}
		if page["in"] != "query" {
			return fmt.Errorf("page.in = %v，期望 query", page["in"])
		}
		schema, err := object(page, "schema")
		if err != nil {
			return err
		}
		if schema["type"] != "integer" {
			return fmt.Errorf("page 类型为 %v，期望 integer", schema["type"])
		}
		if fmt.Sprint(schema["default"]) != "1" {
			return fmt.Errorf("page 默认值为 %v，期望 1", schema["default"])
		}
		return nil
	})

	r.check("path 参数标记为 required", func() error {
		params, err := parameters(spec, "/articles/{id}", "get")
		if err != nil {
			return err
		}
		id, ok := params["id"]
		if !ok {
			return fmt.Errorf("缺少 id 参数")
		}
		if id["in"] != "path" || id["required"] != true {
			return fmt.Errorf("id 参数为 in=%v required=%v", id["in"], id["required"])
		}
		return nil
	})

	r.check("header 参数保留 Enums 与 default", func() error {
		params, err := parameters(spec, "/articles", "post")
		if err != nil {
			return err
		}
		tenant, ok := params["X-Tenant"]
		if !ok {
			return fmt.Errorf("缺少 X-Tenant 参数")
		}
		schema, err := object(tenant, "schema")
		if err != nil {
			return err
		}
		enum, _ := schema["enum"].([]interface{})
		if len(enum) != 2 || enum[0] != "alpha" || enum[1] != "beta" {
			return fmt.Errorf("X-Tenant 的 enum 为 %v", schema["enum"])
		}
		if schema["default"] != "alpha" {
			return fmt.Errorf("X-Tenant 默认值为 %v", schema["default"])
		}
		if dry, ok := params["dry_run"]; ok {
			s, _ := object(dry, "schema")
			if s["type"] != "boolean" {
				return fmt.Errorf("dry_run 类型为 %v，期望 boolean", s["type"])
			}
		}
		return nil
	})

	r.check("body 参数转成 requestBody 并 $ref 到请求模型", func() error {
		ref, err := text(spec, "paths", "/articles", "post", "requestBody",
			"content", "application/json", "schema", "$ref")
		if err != nil {
			return err
		}
		if ref != "#/components/schemas/main.CreateArticleRequest" {
			return fmt.Errorf("requestBody 的 $ref 为 %q", ref)
		}
		return nil
	})

	r.check("Failure 注解生成对应状态码的响应", func() error {
		ref, err := text(spec, "paths", "/articles", "post", "responses", "400",
			"content", "application/json", "schema", "$ref")
		if err != nil {
			return err
		}
		if ref != "#/components/schemas/main.Envelope" {
			return fmt.Errorf("400 响应的 $ref 为 %q", ref)
		}
		return nil
	})

	// 泛型组合的内部类型在生成阶段就已丢失，无法靠后处理还原；
	// 能做的是不让文档谎报类型 —— 下面两条分别验证"没有谎报"和"确实还没还原"。
	r.check("泛型组合不再谎报为其他类型", func() error {
		// 生成器给三个 Envelope{data=X} 生成了同一个叫 data 的 schema，
		// 只保留最后解析到的 ImportResult。留着这个 allOf 等于声称列表接口返回 ImportResult。
		schema, err := object(spec, "paths", "/articles", "get", "responses", "200",
			"content", "application/json", "schema")
		if err != nil {
			return err
		}
		members, ok := schema["allOf"].([]interface{})
		if !ok {
			return nil
		}
		for _, item := range members {
			member, _ := item.(map[string]interface{})
			ref, _ := member["$ref"].(string)
			if ref == "#/components/schemas/data" {
				return fmt.Errorf("仍引用碰撞的 data schema（实际指向 main.ImportResult）")
			}
		}
		return nil
	})

	r.known("Envelope{data=X} 泛型组合保留内部类型", "swag v2 用字段名给组合 schema 命名，所有 Envelope{data=X} 碰撞成同一个 data schema，内部类型在生成阶段即丢失，后处理无法还原；建议改用具名响应类型", func() error {
		data, err := object(spec, "paths", "/articles", "get", "responses", "200",
			"content", "application/json", "schema", "properties", "data")
		if err != nil {
			return err
		}
		if len(data) == 0 {
			return fmt.Errorf("data 属性是空 schema {}，[]Article 类型信息丢失")
		}
		return nil
	})

	r.check("multipart/form-data 请求体是含 file 与 overwrite 的对象", func() error {
		schema, err := object(spec, "paths", "/articles/import", "post", "requestBody",
			"content", "multipart/form-data", "schema")
		if err != nil {
			return err
		}
		if schema["type"] != "object" {
			return fmt.Errorf("schema.type = %v，期望 object", schema["type"])
		}
		props, err := object(schema, "properties")
		if err != nil {
			return fmt.Errorf("requestBody schema 不是对象，实际为 %v", schema)
		}
		file, err := object(props, "file")
		if err != nil {
			return fmt.Errorf("properties 中没有 file 字段")
		}
		if file["type"] != "string" || file["format"] != "binary" {
			return fmt.Errorf("file 字段为 %v，期望 type=string format=binary", file)
		}
		overwrite, err := object(props, "overwrite")
		if err != nil {
			return fmt.Errorf("properties 中没有 overwrite 字段")
		}
		if overwrite["type"] != "boolean" {
			return fmt.Errorf("overwrite 字段为 %v，期望 type=boolean", overwrite)
		}
		return nil
	})

	r.check("含文件的表单不再用 x-www-form-urlencoded", func() error {
		content, err := object(spec, "paths", "/articles/import", "post", "requestBody", "content")
		if err != nil {
			return err
		}
		if _, ok := content["application/x-www-form-urlencoded"]; ok {
			return fmt.Errorf("文件上传接口仍带有 application/x-www-form-urlencoded")
		}
		return nil
	})

	r.check("{file} 响应使用合法的 string/binary 类型", func() error {
		content, err := object(spec, "paths", "/articles/export", "get", "responses", "200", "content")
		if err != nil {
			return err
		}
		if _, ok := content["application/json"]; ok {
			return fmt.Errorf("@Produce text/csv 的接口仍带有 application/json")
		}
		schema, err := object(content, "text/csv", "schema")
		if err != nil {
			return err
		}
		if schema["type"] != "string" || schema["format"] != "binary" {
			return fmt.Errorf("schema 为 %v，期望 type=string format=binary", schema)
		}
		return nil
	})

	r.check("requestBody 不残留 oneOf 占位包装", func() error {
		schema, err := object(spec, "paths", "/articles", "post", "requestBody",
			"content", "application/json", "schema")
		if err != nil {
			return err
		}
		if _, ok := schema["oneOf"]; ok {
			return fmt.Errorf("schema 仍是 oneOf 包装: %v", schema)
		}
		return nil
	})
}

func checkUI(r *report, handler http.Handler) {
	r.check("三套主题各自返回自己的 index.html", func() error {
		bodies := map[string]string{}
		for _, theme := range []string{"default", "minimal", "modern"} {
			rec := get(handler, "/doc/?theme="+theme)
			if rec.Code != http.StatusOK {
				return fmt.Errorf("主题 %s 返回 %d", theme, rec.Code)
			}
			body := rec.Body.String()
			if !strings.Contains(body, "<html") {
				return fmt.Errorf("主题 %s 返回的不是 HTML", theme)
			}
			bodies[theme] = body
		}
		if bodies["default"] == bodies["minimal"] || bodies["minimal"] == bodies["modern"] {
			return fmt.Errorf("不同主题返回了相同内容")
		}
		return nil
	})

	r.check("未知主题回退到 UITheme 指定的默认主题", func() error {
		unknown := get(handler, "/doc/?theme=does-not-exist").Body.String()
		modern := get(handler, "/doc/?theme=modern").Body.String()
		if unknown != modern {
			return fmt.Errorf("未回退到 modern 主题")
		}
		return nil
	})

	r.check("主题的 app.js 可访问", func() error {
		rec := get(handler, "/doc/app.js")
		if rec.Code != http.StatusOK {
			return fmt.Errorf("返回 %d", rec.Code)
		}
		return nil
	})

	r.check("内嵌 CSS 与字体资源可访问", func() error {
		for _, asset := range []string{
			"/doc/assets/css/tailwind.min.css",
			"/doc/assets/css/fontawesome.min.css",
			"/doc/assets/webfonts/fa-solid-900.woff2",
		} {
			rec := get(handler, asset)
			if rec.Code != http.StatusOK {
				return fmt.Errorf("%s 返回 %d", asset, rec.Code)
			}
			if rec.Body.Len() == 0 {
				return fmt.Errorf("%s 内容为空", asset)
			}
		}
		return nil
	})

	r.check("四个文档端点别名返回同一份文档", func() error {
		var first string
		for _, alias := range []string{"/doc/openapi.json", "/doc/swagger.json", "/doc/api-docs", "/doc/doc.json"} {
			rec := get(handler, alias)
			if rec.Code != http.StatusOK {
				return fmt.Errorf("%s 返回 %d", alias, rec.Code)
			}
			if first == "" {
				first = rec.Body.String()
			} else if rec.Body.String() != first {
				return fmt.Errorf("%s 的内容与 /doc/openapi.json 不一致", alias)
			}
		}
		return nil
	})

	r.check("文档端点带 CORS 与 JSON Content-Type", func() error {
		rec := get(handler, "/doc/openapi.json")
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			return fmt.Errorf("Access-Control-Allow-Origin = %q", got)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
			return fmt.Errorf("Content-Type = %q", ct)
		}
		return nil
	})
}

func checkConfigAndSources(r *report, spec map[string]interface{}) {
	r.check("config.json 下发全部前端配置项", func() error {
		handler := goswagger.HTTPHandler(withDocJSON(docConfig(), spec))
		rec := get(handler, "/doc/config.json")
		if rec.Code != http.StatusOK {
			return fmt.Errorf("返回 %d", rec.Code)
		}
		var got map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			return err
		}
		cfg := docConfig()
		if got["title"] != cfg.Title || got["version"] != cfg.Version {
			return fmt.Errorf("title/version 未下发: %v / %v", got["title"], got["version"])
		}
		if got["enableDebug"] != true || got["darkMode"] != true {
			return fmt.Errorf("enableDebug/darkMode 未下发")
		}
		if got["defaultTheme"] != "modern" {
			return fmt.Errorf("defaultTheme = %v，期望 modern", got["defaultTheme"])
		}
		if got["persistParams"] != false {
			return fmt.Errorf("persistParams = %v，期望 false", got["persistParams"])
		}
		if got["goswaggerVersion"] != goswagger.Version {
			return fmt.Errorf("goswaggerVersion = %v，期望 %s", got["goswaggerVersion"], goswagger.Version)
		}
		if got["logo"] != cfg.Logo || got["logoLink"] != cfg.LogoLink {
			return fmt.Errorf("logo/logoLink 未下发")
		}
		themes, _ := got["themes"].([]interface{})
		if len(themes) != 3 {
			return fmt.Errorf("themes = %v", got["themes"])
		}
		headers, _ := got["globalHeaders"].([]interface{})
		if len(headers) != 1 {
			return fmt.Errorf("globalHeaders = %v", got["globalHeaders"])
		}
		envs, _ := got["environments"].([]interface{})
		if len(envs) != 2 {
			return fmt.Errorf("environments = %v", got["environments"])
		}
		return nil
	})

	r.check("PersistParams 未设置时默认为 true", func() error {
		handler := goswagger.HTTPHandler(goswagger.Config{BasePath: "/doc", DocJSON: []byte("{}")})
		var got map[string]interface{}
		if err := json.Unmarshal(get(handler, "/doc/config.json").Body.Bytes(), &got); err != nil {
			return err
		}
		if got["persistParams"] != true {
			return fmt.Errorf("persistParams = %v", got["persistParams"])
		}
		return nil
	})

	r.check("DocJSON 优先于 DocPath", func() error {
		path := filepath.Join(os.TempDir(), "goswagger-verify-docpath.json")
		if err := os.WriteFile(path, []byte(`{"openapi":"3.0.0","info":{"title":"from-file"}}`), 0o644); err != nil {
			return err
		}
		defer os.Remove(path)

		handler := goswagger.HTTPHandler(goswagger.Config{
			BasePath: "/doc",
			DocPath:  path,
			DocJSON:  []byte(`{"openapi":"3.0.0","info":{"title":"from-json"}}`),
		})
		body := get(handler, "/doc/openapi.json").Body.String()
		if !strings.Contains(body, "from-json") {
			return fmt.Errorf("返回的是 %s", body)
		}
		return nil
	})

	r.check("DocPath 从文件读取文档", func() error {
		path := filepath.Join(os.TempDir(), "goswagger-verify-docpath2.json")
		if err := os.WriteFile(path, []byte(`{"openapi":"3.0.0","info":{"title":"from-file"}}`), 0o644); err != nil {
			return err
		}
		defer os.Remove(path)

		handler := goswagger.HTTPHandler(goswagger.Config{BasePath: "/doc", DocPath: path})
		if body := get(handler, "/doc/openapi.json").Body.String(); !strings.Contains(body, "from-file") {
			return fmt.Errorf("返回的是 %s", body)
		}
		return nil
	})

	r.check("无任何文档来源时返回 404 与说明", func() error {
		handler := goswagger.HTTPHandler(goswagger.Config{BasePath: "/doc"})
		rec := get(handler, "/doc/openapi.json")
		if rec.Code != http.StatusNotFound {
			return fmt.Errorf("返回 %d，期望 404", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "not found") {
			return fmt.Errorf("响应体为 %s", rec.Body.String())
		}
		return nil
	})

	r.check("自定义 BasePath 生效", func() error {
		cfg := withDocJSON(docConfig(), spec)
		cfg.BasePath = "/apidoc"

		handler := goswagger.HTTPHandler(cfg)
		if rec := get(handler, "/apidoc/config.json"); rec.Code != http.StatusOK {
			return fmt.Errorf("/apidoc/config.json 返回 %d", rec.Code)
		}
		if rec := get(handler, "/apidoc/openapi.json"); rec.Code != http.StatusOK {
			return fmt.Errorf("/apidoc/openapi.json 返回 %d", rec.Code)
		}
		return nil
	})

	r.check("Swagger 2.0 文档被转换为 OpenAPI 3", func() error {
		handler := goswagger.HTTPHandler(goswagger.Config{
			BasePath: "/doc",
			DocJSON: []byte(`{
				"swagger": "2.0",
				"info": {"title": "legacy"},
				"host": "legacy.example.com",
				"basePath": "/v1",
				"schemes": ["https"],
				"definitions": {"Item": {"type": "object"}},
				"paths": {"/items": {"post": {
					"parameters": [{"in": "body", "name": "body", "required": true,
						"schema": {"$ref": "#/definitions/Item"}}],
					"responses": {"200": {"description": "ok",
						"schema": {"$ref": "#/definitions/Item"}}}
				}}}
			}`),
		})
		var got map[string]interface{}
		if err := json.Unmarshal(get(handler, "/doc/openapi.json").Body.Bytes(), &got); err != nil {
			return err
		}
		if _, ok := got["swagger"]; ok {
			return fmt.Errorf("返回的仍带有 swagger 字段")
		}
		version, _ := got["openapi"].(string)
		if !strings.HasPrefix(version, "3.") {
			return fmt.Errorf("openapi 字段为 %q", version)
		}
		// definitions 应迁移到 components.schemas
		if _, err := object(got, "components", "schemas", "Item"); err != nil {
			return fmt.Errorf("definitions 未迁移到 components.schemas: %v", err)
		}
		// host + basePath + schemes 应合成 servers
		servers, _ := got["servers"].([]interface{})
		if len(servers) == 0 {
			return fmt.Errorf("host/basePath 未合成 servers")
		}
		first, _ := servers[0].(map[string]interface{})
		if url, _ := first["url"].(string); url != "https://legacy.example.com/v1" {
			return fmt.Errorf("servers[0].url = %q", url)
		}
		// body 参数应转成 requestBody
		if _, err := object(got, "paths", "/items", "post", "requestBody",
			"content", "application/json", "schema"); err != nil {
			return fmt.Errorf("body 参数未转成 requestBody: %v", err)
		}
		return nil
	})
}

// checkFrontend 检查内嵌前端对 OpenAPI 3 的字段兼容性。
//
// 调试面板原本只认 Swagger 2.0 的 p.type / p.enum / p.default，
// 导致 OpenAPI 3 文档下参数类型一律显示 string、文件上传框永远不渲染。
func checkFrontend(r *report, handler http.Handler) {
	for _, theme := range []string{"default", "minimal", "modern"} {
		theme := theme
		r.check("["+theme+"] 调试面板兼容 OpenAPI 3 的 schema 字段", func() error {
			rec := get(handler, "/doc/app.js?theme="+theme)
			if rec.Code != http.StatusOK {
				return fmt.Errorf("app.js 返回 %d", rec.Code)
			}
			source := rec.Body.String()

			for _, want := range []string{
				"paramSchema.type",                // 类型回退到 schema.type
				"paramSchema.enum",                // 枚举回退到 schema.enum
				"paramSchema.default",             // 默认值回退到 schema.default
				"paramSchema.format === 'binary'", // 文件识别 string/binary
			} {
				if !strings.Contains(source, want) {
					return fmt.Errorf("app.js 缺少 %s", want)
				}
			}
			// 旧的硬编码写法不应残留
			if strings.Contains(source, "const paramType = p.type || 'string'") {
				return fmt.Errorf("app.js 仍在无条件回退到 'string'")
			}
			return nil
		})

		r.check("["+theme+"] 表单类 requestBody 展开为 formData 参数", func() error {
			source := get(handler, "/doc/app.js?theme="+theme).Body.String()

			if !strings.Contains(source, "function formParamsFromRequestBody") {
				return fmt.Errorf("app.js 没有 formParamsFromRequestBody")
			}
			// 参数表格与调试面板都要接上，否则文件上传接口会显示"无请求参数"
			if strings.Count(source, "formParamsFromRequestBody(api.requestBody)") < 2 {
				return fmt.Errorf("参数表格或调试面板未接入 formParamsFromRequestBody")
			}
			// JSON 请求体区块不能再被表单类 requestBody 触发
			if strings.Contains(source, "const hasBody = api.requestBody ||") {
				return fmt.Errorf("调试面板仍会为表单类 requestBody 渲染 JSON 请求体")
			}
			return nil
		})
	}
}

func checkFrameworkAgnostic(r *report, spec map[string]interface{}) {
	gin.SetMode(gin.TestMode)

	r.check("Gin Handler 与标准 http.Handler 行为一致", func() error {
		cfg := withDocJSON(docConfig(), spec)
		cfg.BasePath = "/doc"

		engine := gin.New()
		engine.GET("/doc/*any", goswagger.Handler(cfg))

		plain := goswagger.HTTPHandler(cfg)

		for _, target := range []string{"/doc/config.json", "/doc/openapi.json", "/doc/?theme=minimal"} {
			viaGin := get(engine, target)
			viaHTTP := get(plain, target)
			if viaGin.Code != viaHTTP.Code {
				return fmt.Errorf("%s: Gin 返回 %d，标准库返回 %d", target, viaGin.Code, viaHTTP.Code)
			}
			if viaGin.Body.String() != viaHTTP.Body.String() {
				return fmt.Errorf("%s: 两种方式返回的内容不一致", target)
			}
		}
		return nil
	})

	r.check("RegisterRoutes 挂到 Gin 路由组可用", func() error {
		cfg := withDocJSON(docConfig(), spec)
		cfg.BasePath = "/group-doc"

		engine := gin.New()
		goswagger.RegisterRoutes(engine.Group("/group-doc"), cfg)

		if rec := get(engine, "/group-doc/config.json"); rec.Code != http.StatusOK {
			return fmt.Errorf("返回 %d", rec.Code)
		}
		return nil
	})
}

// withDocJSON 复用已生成的文档，避免重复触发生成器。
func withDocJSON(cfg goswagger.Config, spec map[string]interface{}) goswagger.Config {
	raw, _ := json.Marshal(spec)
	cfg.AutoGenerate = false
	cfg.DocJSON = raw
	return cfg
}

func fetchSpec(handler http.Handler, target string) (map[string]interface{}, error) {
	rec := get(handler, target)
	if rec.Code != http.StatusOK {
		return nil, fmt.Errorf("%s 返回 %d", target, rec.Code)
	}
	var spec map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		return nil, err
	}
	return spec, nil
}

func get(handler http.Handler, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

// parameters 把某个操作的 parameters 数组按参数名索引。
func parameters(spec map[string]interface{}, path, method string) (map[string]map[string]interface{}, error) {
	op, err := object(spec, "paths", path, method)
	if err != nil {
		return nil, err
	}
	list, ok := op["parameters"].([]interface{})
	if !ok {
		return nil, fmt.Errorf("%s %s 没有 parameters", strings.ToUpper(method), path)
	}
	result := make(map[string]map[string]interface{}, len(list))
	for _, item := range list {
		param, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		name, _ := param["name"].(string)
		result[name] = param
	}
	return result, nil
}

// object 按 key 逐层下钻取出嵌套对象。
func object(root map[string]interface{}, keys ...string) (map[string]interface{}, error) {
	current := root
	for i, key := range keys {
		value, ok := current[key]
		if !ok {
			return nil, fmt.Errorf("路径 %s 不存在", strings.Join(keys[:i+1], "."))
		}
		next, ok := value.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("路径 %s 不是对象，实际为 %T", strings.Join(keys[:i+1], "."), value)
		}
		current = next
	}
	return current, nil
}

func text(root map[string]interface{}, keys ...string) (string, error) {
	parent, err := object(root, keys[:len(keys)-1]...)
	if err != nil {
		return "", err
	}
	last := keys[len(keys)-1]
	value, ok := parent[last].(string)
	if !ok {
		return "", fmt.Errorf("路径 %s 不是字符串", strings.Join(keys, "."))
	}
	return value, nil
}
