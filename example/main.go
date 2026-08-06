package main

import (
	"net/http"

	goswagger "github.com/chenzikun/go-swagger"
	"github.com/gin-gonic/gin"
)

// @title       Pet Store API
// @version     1.0.0
// @description A simple example API built with go-swagger.
// @host        localhost:9090
// @BasePath    /api/v1

func main() {
	r := gin.Default()

	// Mount go-swagger UI at /doc/
	r.GET("/doc/*any", goswagger.Handler(goswagger.Config{
		Title:        "Pet Store API",
		BasePath:     "/doc",
		AutoGenerate: true,
		EnableDebug:  true,
		UITheme:      goswagger.ThemeModern,
	}))

	// API routes
	api := r.Group("/api/v1")
	api.GET("/pets", listPets)
	api.GET("/pets/:id", getPet)
	api.POST("/pets", createPet)
	api.DELETE("/pets/:id", deletePet)

	r.Run(":9090")
}

// Pet represents a pet.
type Pet struct {
	ID   int    `json:"id"   example:"1"`
	Name string `json:"name" example:"Fido"`
	Kind string `json:"kind" example:"dog"`
}

// @Summary  List all pets
// @Tags     Pets
// @Produce  json
// @Param    kind  query  string  false  "Filter by kind (dog/cat/...)"
// @Success  200   {array}   Pet
// @Router   /pets [get]
func listPets(c *gin.Context) {
	c.JSON(http.StatusOK, []Pet{{ID: 1, Name: "Fido", Kind: "dog"}})
}

// @Summary  Get a pet by ID
// @Tags     Pets
// @Produce  json
// @Param    id   path  int  true  "Pet ID"
// @Success  200  {object}  Pet
// @Failure  404  {object}  map[string]string
// @Router   /pets/{id} [get]
func getPet(c *gin.Context) {
	c.JSON(http.StatusOK, Pet{ID: 1, Name: "Fido", Kind: "dog"})
}

// @Summary  Create a pet
// @Tags     Pets
// @Accept   json
// @Produce  json
// @Param    pet  body      Pet  true  "Pet to create"
// @Success  201  {object}  Pet
// @Failure  400  {object}  map[string]string
// @Router   /pets [post]
func createPet(c *gin.Context) {
	var pet Pet
	if err := c.ShouldBindJSON(&pet); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	pet.ID = 2
	c.JSON(http.StatusCreated, pet)
}

// @Summary  Delete a pet
// @Tags     Pets
// @Param    id  path  int  true  "Pet ID"
// @Success  204
// @Router   /pets/{id} [delete]
func deletePet(c *gin.Context) {
	c.Status(http.StatusNoContent)
}
