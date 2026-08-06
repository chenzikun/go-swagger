package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"

	qingfeng "github.com/buyfakett/qingfeng"
	"github.com/gin-gonic/gin"
)

// @title QingFeng 能力验证 API
// @version 3.0.0
// @description example2 用于验证青锋的文档生成与 UI 托管能力
// @host localhost:8081
// @BasePath /api/v2

func main() {
	serve := flag.Bool("serve", false, "启动 HTTP 服务而不是执行能力验证")
	addr := flag.String("addr", ":8081", "-serve 模式监听地址")
	flag.Parse()

	if *serve {
		runServer(*addr)
		return
	}

	if !runVerification(os.Stdout) {
		os.Exit(1)
	}
}

// runServer 以 Gin 托管青锋 UI，便于人工浏览三套主题。
func runServer(addr string) {
	r := gin.Default()
	r.GET("/doc/*any", qingfeng.Handler(docConfig()))
	registerRoutes(r)

	fmt.Printf("QingFeng UI: http://localhost%s/doc/\n", addr)
	if err := r.Run(addr); err != nil {
		fmt.Fprintln(os.Stderr, "server error:", err)
		os.Exit(1)
	}
}

// docConfig 是被验证的目标配置，尽量覆盖 Config 的各个字段。
func docConfig() qingfeng.Config {
	persist := false
	return qingfeng.Config{
		Title:       "QingFeng 能力验证",
		Description: "由 example2 生成的 OpenAPI 3.0 文档",
		Version:     "3.0.0",
		// 故意与 @host 注解不同，用于检查 Config.Host 是否真的会写进 servers
		Host:          "api.verify.local:9999",
		BasePath:      "/doc",
		AutoGenerate:  true,
		EnableDebug:   true,
		DarkMode:      true,
		UITheme:       qingfeng.ThemeModern,
		PersistParams: &persist,
		Logo:          "https://example.com/logo.png",
		LogoLink:      "https://github.com/buyfakett/qingfeng",
		GlobalHeaders: []qingfeng.Header{
			{Key: "X-Api-Key", Value: "verify-key"},
		},
		Environments: []qingfeng.Environment{
			{Name: "本地", BaseURL: "/api/v2"},
			{Name: "生产", BaseURL: "https://api.example.com/api/v2"},
		},
	}
}

func registerRoutes(r *gin.Engine) {
	api := r.Group("/api/v2")
	{
		api.GET("/articles", listArticles)
		api.GET("/articles/:id", getArticle)
		api.POST("/articles", createArticle)
		api.DELETE("/articles/:id", deleteArticle)
		api.POST("/articles/import", importArticles)
		api.GET("/articles/export", exportArticles)
	}
}

// Article 文章模型
type Article struct {
	ID     int      `json:"id" example:"1"`
	Title  string   `json:"title" example:"青锋入门"`
	Author Author   `json:"author"`
	Tags   []string `json:"tags" example:"go,swagger"`
}

// Author 作者模型，用于验证嵌套 schema 的 $ref 生成
type Author struct {
	Name  string `json:"name" example:"张三"`
	Email string `json:"email" example:"zhangsan@example.com"`
}

// Envelope 统一响应包装
type Envelope struct {
	Code    int         `json:"code" example:"200"`
	Message string      `json:"message" example:"success"`
	Data    interface{} `json:"data"`
}

// CreateArticleRequest 创建文章请求
type CreateArticleRequest struct {
	Title  string   `json:"title" example:"青锋入门"`
	Author Author   `json:"author"`
	Tags   []string `json:"tags" example:"go,swagger"`
}

// ImportResult 导入结果
type ImportResult struct {
	Filename string `json:"filename" example:"articles.csv"`
	Rows     int    `json:"rows" example:"42"`
}

// @Summary 文章列表
// @Description 分页查询文章
// @Tags Article
// @Produce json
// @Param page query int false "页码" default(1)
// @Param size query int false "每页数量" default(10)
// @Param keyword query string false "标题关键字"
// @Success 200 {object} Envelope{data=[]Article}
// @Router /articles [get]
func listArticles(c *gin.Context) {
	articles := []Article{
		{ID: 1, Title: "青锋入门", Author: Author{Name: "张三", Email: "zhangsan@example.com"}, Tags: []string{"go"}},
	}
	c.JSON(http.StatusOK, Envelope{Code: 200, Message: "success", Data: articles})
}

// @Summary 文章详情
// @Tags Article
// @Produce json
// @Param id path int true "文章ID"
// @Success 200 {object} Envelope{data=Article}
// @Failure 404 {object} Envelope
// @Router /articles/{id} [get]
func getArticle(c *gin.Context) {
	article := Article{ID: 1, Title: "青锋入门", Author: Author{Name: "张三"}}
	c.JSON(http.StatusOK, Envelope{Code: 200, Message: "success", Data: article})
}

// @Summary 创建文章
// @Tags Article
// @Accept json
// @Produce json
// @Param X-Tenant header string true "租户标识" Enums(alpha, beta) default(alpha)
// @Param dry_run header bool false "只校验不落库" default(false)
// @Param request body CreateArticleRequest true "文章内容"
// @Success 201 {object} Envelope{data=Article}
// @Failure 400 {object} Envelope
// @Router /articles [post]
func createArticle(c *gin.Context) {
	var req CreateArticleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, Envelope{Code: 400, Message: err.Error()})
		return
	}
	c.JSON(http.StatusCreated, Envelope{Code: 201, Message: "created", Data: Article{
		ID: 2, Title: req.Title, Author: req.Author, Tags: req.Tags,
	}})
}

// @Summary 删除文章
// @Tags Article
// @Produce json
// @Param Authorization header string true "Bearer Token"
// @Param id path int true "文章ID"
// @Success 200 {object} Envelope
// @Router /articles/{id} [delete]
func deleteArticle(c *gin.Context) {
	c.JSON(http.StatusOK, Envelope{Code: 200, Message: "deleted"})
}

// @Summary 导入文章
// @Description 通过 CSV 批量导入，用于验证 multipart/form-data 的文档生成
// @Tags Article
// @Accept multipart/form-data
// @Produce json
// @Param file formData file true "CSV 文件"
// @Param overwrite formData bool false "覆盖同名文章" default(false)
// @Success 200 {object} Envelope{data=ImportResult}
// @Failure 400 {object} Envelope
// @Router /articles/import [post]
func importArticles(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, Envelope{Code: 400, Message: "请选择文件: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, Envelope{Code: 200, Message: "success", Data: ImportResult{
		Filename: file.Filename, Rows: 42,
	}})
}

// @Summary 导出文章
// @Description 导出为 CSV，用于验证 {file} 响应的文档生成
// @Tags Article
// @Produce text/csv
// @Param keyword query string false "标题关键字"
// @Success 200 {file} file "CSV 文件"
// @Router /articles/export [get]
func exportArticles(c *gin.Context) {
	c.Header("Content-Disposition", "attachment; filename=articles.csv")
	c.Data(http.StatusOK, "text/csv", []byte("id,title\n1,青锋入门\n"))
}
