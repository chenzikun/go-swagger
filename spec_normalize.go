package goswagger

import (
	"encoding/json"
	"log"
	"sort"
	"strings"
)

// normalizeSpec 修正 swag 生成器输出里不符合 OpenAPI 3 规范的部分。
//
// swaggo/swag/v2 目前仍是 rc 版本，产出的文档有几处不合规或退化，直接交给前端和第三方
// 工具会出问题。这里在文档离开生成器之前统一修正：
//
//   - type: "file" 不是合法的 OpenAPI 3 类型，改成 type: string + format: binary
//   - formData 参数被塞进 application/x-www-form-urlencoded 的 oneOf 里，
//     改成 multipart/form-data 下带 properties 的对象
//   - requestBody / 响应的 schema 被包进只有一个有效成员的 oneOf，拆掉外层包装
//   - servers[].url 缺少 scheme，补成绝对地址
//   - Envelope{data=X} 这类泛型组合会碰撞成同一个 schema，去掉误导性的 allOf 引用
//
// 传入的 data 必须是 JSON 文档；解析失败时原样返回，不影响主流程。
func normalizeSpec(data []byte, cfg generatorConfig) []byte {
	var spec map[string]interface{}
	if err := json.Unmarshal(data, &spec); err != nil {
		return data
	}

	normalizeServers(spec, cfg)
	collided := collidedSchemaNames(spec)
	normalizePaths(spec, collided)
	normalizeFileTypes(spec["components"])

	if len(collided) > 0 {
		log.Printf("[GoSwagger] 警告: 泛型组合 schema 名称碰撞 %v，"+
			"生成器无法区分各响应的内部类型，已移除误导性引用。"+
			"建议改用具名响应类型（如 ArticleListResponse）替代 Envelope{data=X}",
			collided)
	}

	normalized, err := json.Marshal(spec)
	if err != nil {
		return data
	}
	return normalized
}

// normalizeServers 补全 servers[].url 的 scheme，并让 Config.Host 生效。
//
// swag 把 @host 与 @BasePath 直接拼成 "localhost:8080/api/v1"，不是合法的绝对 URL，
// 前端拿它当 baseUrl 会失败。
func normalizeServers(spec map[string]interface{}, cfg generatorConfig) {
	servers, _ := spec["servers"].([]interface{})
	if len(servers) == 0 && cfg.Host != "" {
		servers = []interface{}{map[string]interface{}{"url": cfg.Host}}
	}

	for _, item := range servers {
		server, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		url, _ := server["url"].(string)

		// Config.Host 覆盖注解里的 @host，但保留 @BasePath 带来的路径部分
		if cfg.Host != "" {
			url = cfg.Host + pathOf(url)
		}
		if url == "" || strings.HasPrefix(url, "/") ||
			strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
			server["url"] = url
			continue
		}

		scheme := "https://"
		if isLocalHost(url) {
			scheme = "http://"
		}
		server["url"] = scheme + url
	}

	if len(servers) > 0 {
		spec["servers"] = servers
	}
}

// pathOf 取出 url 里 host 之后的路径部分，例如
// "localhost:8080/api/v1" -> "/api/v1"，"https://x.com/api" -> "/api"。
func pathOf(url string) string {
	rest := url
	for _, scheme := range []string{"http://", "https://"} {
		rest = strings.TrimPrefix(rest, scheme)
	}
	if i := strings.Index(rest, "/"); i >= 0 {
		return rest[i:]
	}
	return ""
}

func isLocalHost(url string) bool {
	host := url
	if i := strings.IndexAny(host, "/"); i >= 0 {
		host = host[:i]
	}
	if i := strings.LastIndex(host, ":"); i >= 0 {
		host = host[:i]
	}
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "0.0.0.0"
}

// collidedSchemaNames 找出因泛型组合而碰撞的 schema 名。
//
// swag 用字段名给 Envelope{data=X} 生成的组合 schema 命名，于是所有 {data=...}
// 都collapse 成同一个叫 "data" 的 schema，只保留最后解析到的类型。这类名字不含包名
// （正常的是 "main.Article"），据此识别。
func collidedSchemaNames(spec map[string]interface{}) []string {
	schemas, ok := dig(spec, "components", "schemas")
	if !ok {
		return nil
	}

	var names []string
	for name := range schemas {
		if !strings.Contains(name, ".") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func normalizePaths(spec map[string]interface{}, collided []string) {
	paths, ok := spec["paths"].(map[string]interface{})
	if !ok {
		return
	}

	for _, methods := range paths {
		operations, ok := methods.(map[string]interface{})
		if !ok {
			continue
		}
		for _, operation := range operations {
			op, ok := operation.(map[string]interface{})
			if !ok {
				continue
			}
			normalizeRequestBody(op)
			normalizeResponses(op, collided)
			normalizeFileTypes(op["parameters"])
		}
	}
}

// normalizeRequestBody 修正请求体：拆掉 oneOf 包装，并把 formData 参数还原成
// multipart/form-data 下的对象。
func normalizeRequestBody(op map[string]interface{}) {
	body, ok := op["requestBody"].(map[string]interface{})
	if !ok {
		return
	}
	content, ok := body["content"].(map[string]interface{})
	if !ok {
		return
	}

	// swag 把 formData 参数放进 x-www-form-urlencoded 的 oneOf 列表，
	// 同时留一个空的 multipart/form-data。合并成一个带 properties 的对象。
	if formData, ok := content["application/x-www-form-urlencoded"].(map[string]interface{}); ok {
		if merged, hasFile := formDataObject(formData); merged != nil {
			mediaType := "application/x-www-form-urlencoded"
			if hasFile {
				// 含文件的表单必须用 multipart/form-data
				mediaType = "multipart/form-data"
				delete(content, "application/x-www-form-urlencoded")
			}
			delete(content, "multipart/form-data")
			content[mediaType] = map[string]interface{}{"schema": merged}
		}
	}

	for _, item := range content {
		mediaType, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if schema, ok := mediaType["schema"].(map[string]interface{}); ok {
			mediaType["schema"] = unwrapOneOf(schema)
		}
	}

	normalizeFileTypes(content)
}

// formDataObject 把 oneOf 形式的 formData 参数列表转成对象 schema，
// 返回值第二项表示其中是否含文件字段。
func formDataObject(formData map[string]interface{}) (map[string]interface{}, bool) {
	schema, ok := formData["schema"].(map[string]interface{})
	if !ok {
		return nil, false
	}
	members, ok := schema["oneOf"].([]interface{})
	if !ok || len(members) == 0 {
		return nil, false
	}

	properties := map[string]interface{}{}
	var required []interface{}
	hasFile := false

	for _, item := range members {
		member, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		// swag 把参数名放在 title 里
		name, _ := member["title"].(string)
		if name == "" {
			continue
		}

		field := map[string]interface{}{}
		for key, value := range member {
			if key == "title" {
				continue
			}
			field[key] = value
		}
		if field["type"] == "file" {
			field["type"] = "string"
			field["format"] = "binary"
			hasFile = true
		}
		if isRequired, _ := member["required"].(bool); isRequired {
			required = append(required, name)
			delete(field, "required")
		}
		properties[name] = field
	}

	if len(properties) == 0 {
		return nil, false
	}

	object := map[string]interface{}{
		"type":       "object",
		"properties": properties,
	}
	if len(required) > 0 {
		object["required"] = required
	}
	return object, hasFile
}

// normalizeResponses 拆掉响应 schema 的 oneOf 包装，并移除指向碰撞 schema 的 allOf 引用。
func normalizeResponses(op map[string]interface{}, collided []string) {
	responses, ok := op["responses"].(map[string]interface{})
	if !ok {
		return
	}

	for _, item := range responses {
		response, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		content, ok := response["content"].(map[string]interface{})
		if !ok {
			continue
		}
		for _, mediaItem := range content {
			mediaType, ok := mediaItem.(map[string]interface{})
			if !ok {
				continue
			}
			schema, ok := mediaType["schema"].(map[string]interface{})
			if !ok {
				continue
			}
			schema = unwrapOneOf(schema)
			dropCollidedAllOf(schema, collided)
			mediaType["schema"] = schema
		}
		normalizeFileTypes(content)
	}
}

// unwrapOneOf 拆掉只有一个有效成员的 oneOf 包装。
//
// swag rc5 会把 requestBody 的 schema 包成
// oneOf: [{type: object}, {$ref: ...}]，其中 {type: object} 是无信息量的占位，
// 留着会让"任意对象都合法"。只剩一个有效成员时直接提升为该成员。
func unwrapOneOf(schema map[string]interface{}) map[string]interface{} {
	members, ok := schema["oneOf"].([]interface{})
	if !ok || len(members) < 2 {
		return schema
	}

	var meaningful []map[string]interface{}
	for _, item := range members {
		member, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if isPlaceholderSchema(member) {
			continue
		}
		meaningful = append(meaningful, member)
	}

	if len(meaningful) != 1 {
		return schema
	}

	// 保留 oneOf 之外的兄弟字段（description 等）
	result := map[string]interface{}{}
	for key, value := range schema {
		if key != "oneOf" {
			result[key] = value
		}
	}
	for key, value := range meaningful[0] {
		result[key] = value
	}
	return result
}

// isPlaceholderSchema 判断是不是 {"type":"object"} 这种没有任何约束的占位 schema。
func isPlaceholderSchema(schema map[string]interface{}) bool {
	if len(schema) != 1 {
		return false
	}
	return schema["type"] == "object"
}

// dropCollidedAllOf 移除指向碰撞 schema 的 allOf 引用。
//
// 泛型组合碰撞后，allOf 会指向一个"最后一个解析到的类型"，等于给响应贴了个错误的类型。
// 与其撒谎，不如让 data 保持未知。
func dropCollidedAllOf(schema map[string]interface{}, collided []string) {
	if len(collided) == 0 {
		return
	}
	members, ok := schema["allOf"].([]interface{})
	if !ok {
		return
	}

	var kept []interface{}
	for _, item := range members {
		member, ok := item.(map[string]interface{})
		if !ok {
			kept = append(kept, item)
			continue
		}
		ref, _ := member["$ref"].(string)
		if name := strings.TrimPrefix(ref, "#/components/schemas/"); name != ref &&
			containsString(collided, name) {
			continue
		}
		kept = append(kept, item)
	}

	if len(kept) == 0 {
		delete(schema, "allOf")
		return
	}
	schema["allOf"] = kept
}

// normalizeFileTypes 递归把 type: "file" 换成合法的 type: string + format: binary。
// OpenAPI 3 里没有 file 类型，二进制内容用 string/binary 表示。
func normalizeFileTypes(node interface{}) {
	switch value := node.(type) {
	case map[string]interface{}:
		if value["type"] == "file" {
			value["type"] = "string"
			if _, ok := value["format"]; !ok {
				value["format"] = "binary"
			}
		}
		for _, child := range value {
			normalizeFileTypes(child)
		}
	case []interface{}:
		for _, child := range value {
			normalizeFileTypes(child)
		}
	}
}

// dig 逐层取出嵌套对象。
func dig(root map[string]interface{}, keys ...string) (map[string]interface{}, bool) {
	current := root
	for _, key := range keys {
		next, ok := current[key].(map[string]interface{})
		if !ok {
			return nil, false
		}
		current = next
	}
	return current, true
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
