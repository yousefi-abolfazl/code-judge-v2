package frontend
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v4"
)

const backendAPI = "http://backend:8080/api"

// --- Structs for API responses ---

type Problem struct {
	ID          uint   `json:"id"`
	Title       string `json:"title"`
	Statement   string `json:"statement"`
	TimeLimit   int    `json:"time_limit"`
	MemoryLimit int    `json:"memory_limit"`
	Input       string `json:"input"`
	Output      string `json:"output"`
}

type ProblemsResponse struct {
	Problems []Problem `json:"problems"`
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"pageSize"`
}

type SubmissionsResponse struct {
	Submissions []struct {
		ID        uint      `json:"id"`
		ProblemID uint      `json:"problem_id"`
		Status    string    `json:"status"`
		Result    string    `json:"result"`
		CreatedAt time.Time `json:"created_at"`
	} `json:"submissions"`
	Total    int `json:"total"`
	Page     int `json:"page"`
	PageSize int `json:"pageSize"`
}

type UserProfileResponse struct {
	User struct {
		ID        uint      `json:"id"`
		Username  string    `json:"username"`
		Email     string    `json:"email"`
		Role      string    `json:"role"`
		CreatedAt time.Time `json:"created_at"`
	} `json:"user"`
	Stats struct {
		TotalSubmissions      int `json:"total_submissions"`
		SuccessfulSubmissions int `json:"successful_submissions"`
	} `json:"stats"`
}

// --- Main Application Setup ---

func main() {
	r := gin.Default()

	// Register custom template functions
	r.SetFuncMap(template.FuncMap{
		"ToLower": strings.ToLower,
		"Replace": strings.NewReplacer(" ", "-").Replace,
	})

	r.Static("/static", "./static")
	r.LoadHTMLGlob("templates/*.html")

	// This middleware runs for ALL requests. It sets login status and user info.
	r.Use(AuthInfoMiddleware())

	// --- Public Routes (No login required) ---
	r.GET("/", homeHandler)
	r.GET("/login", loginFormHandler)
	r.POST("/login", loginHandler)
	r.GET("/register", registerFormHandler)
	r.POST("/register", registerHandler)
	r.GET("/logout", logoutHandler)

	// --- Protected Routes (Login required) ---
	authorized := r.Group("/")
	authorized.Use(RequireAuthMiddleware())
	{
		authorized.GET("/problems", problemsListHandler)
		authorized.GET("/problems/new", createProblemFormHandler)
		authorized.POST("/problems/new", createProblemHandler)
		authorized.GET("/problems/:id", problemDetailHandler)
		authorized.POST("/problems/:id/submit", submitCodeHandler)
		authorized.GET("/submissions/me", mySubmissionsHandler)
		authorized.GET("/users/:id", userProfileHandler)
	}

	r.Run(":2020")
}

// --- Middlewares ---

// AuthInfoMiddleware checks for a JWT cookie and sets user info in the context.
func AuthInfoMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		tokenStr, err := c.Cookie("jwt_token")
		c.Set("IsLoggedIn", false)

		if err == nil && tokenStr != "" {
			token, _, _ := new(jwt.Parser).ParseUnverified(tokenStr, jwt.MapClaims{})
			if claims, ok := token.Claims.(jwt.MapClaims); ok {
				if userIDFloat, ok := claims["user_id"].(float64); ok {
					c.Set("IsLoggedIn", true)
					c.Set("UserID", uint(userIDFloat))
					c.Set("jwt_token", tokenStr)
				}
			}
		}
		c.Next()
	}
}

// RequireAuthMiddleware aborts the request if the user is not logged in.
func RequireAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !c.GetBool("IsLoggedIn") {
			c.Redirect(http.StatusFound, "/login")
			c.Abort()
			return
		}
		c.Next()
	}
}

// --- Route Handlers ---

// Home Page
func homeHandler(c *gin.Context) {
	log.Println("--- Executing homeHandler for GET / ---")
	c.HTML(http.StatusOK, "index.html", gin.H{
		"IsLoggedIn": c.GetBool("IsLoggedIn"),
		"UserID":     c.GetUint("UserID"),
	})
}

// Auth Handlers
func loginFormHandler(c *gin.Context) {
	log.Println("--- Executing loginFormHandler for GET /login ---")
	c.HTML(http.StatusOK, "login.html", nil)
}

func loginHandler(c *gin.Context) {
	log.Println("--- Executing loginHandler for POST /login ---")
	jsonData, _ := json.Marshal(map[string]string{
		"username": c.PostForm("username"),
		"password": c.PostForm("password"),
	})
	resp, err := http.Post(backendAPI+"/auth/login", "application/json", bytes.NewBuffer(jsonData))
	if err != nil || resp.StatusCode != http.StatusOK {
		c.HTML(http.StatusOK, "login.html", gin.H{"ErrorMessage": "Invalid username or password."})
		return
	}
	body, _ := io.ReadAll(resp.Body)
	var result map[string]string
	json.Unmarshal(body, &result)
	c.SetCookie("jwt_token", result["token"], int(time.Hour.Seconds()*24), "/", "", false, true)
	c.Redirect(http.StatusFound, "/problems")
}

func registerFormHandler(c *gin.Context) {
	log.Println("--- Executing registerFormHandler for GET /register ---")
	c.HTML(http.StatusOK, "register.html", nil)
}

func registerHandler(c *gin.Context) {
	log.Println("--- Executing registerHandler for GET /register ---")
	jsonData, _ := json.Marshal(map[string]string{
		"username": c.PostForm("username"),
		"email":    c.PostForm("email"),
		"password": c.PostForm("password"),
	})
	resp, err := http.Post(backendAPI+"/auth/register", "application/json", bytes.NewBuffer(jsonData))
	if err != nil || resp.StatusCode != http.StatusCreated {
		c.HTML(http.StatusOK, "register.html", gin.H{"ErrorMessage": "Registration failed. Username or email may already exist."})
		return
	}
	c.Redirect(http.StatusFound, "/login")
}

func logoutHandler(c *gin.Context) {
	c.SetCookie("jwt_token", "", -1, "/", "", false, true)
	c.Redirect(http.StatusFound, "/")
}

// Problem Handlers
func problemsListHandler(c *gin.Context) {
	pageStr := c.DefaultQuery("page", "1")
	page, _ := strconv.Atoi(pageStr)
	pageSize := 10

	resp, err := fetchAuthenticated(c, "GET", fmt.Sprintf("%s/problems?page=%d&pageSize=%d", backendAPI, page, pageSize), nil)
	if err != nil {
		handleAuthError(c, err)
		return
	}
	defer resp.Body.Close()

	var problemsResp ProblemsResponse
	json.NewDecoder(resp.Body).Decode(&problemsResp)

	totalPages := int(math.Ceil(float64(problemsResp.Total) / float64(pageSize)))

	c.HTML(http.StatusOK, "problems.html", gin.H{
		"IsLoggedIn": c.GetBool("IsLoggedIn"), "UserID": c.GetUint("UserID"),
		"Problems": problemsResp.Problems,
		"Page":     page, "TotalPages": totalPages,
		"PrevPage": page - 1, "NextPage": page + 1,
	})
}

func problemDetailHandler(c *gin.Context) {
	problemID := c.Param("id")
	resp, err := fetchAuthenticated(c, "GET", backendAPI+"/problems/"+problemID, nil)
	if err != nil {
		handleAuthError(c, err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		c.HTML(http.StatusNotFound, "layout.html", gin.H{"IsLoggedIn": c.GetBool("IsLoggedIn"), "UserID": c.GetUint("UserID")})
		return
	}

	var problem Problem
	json.NewDecoder(resp.Body).Decode(&problem)

	c.HTML(http.StatusOK, "problem_detail.html", gin.H{
		"IsLoggedIn": c.GetBool("IsLoggedIn"), "UserID": c.GetUint("UserID"),
		"Problem": problem,
	})
}

func createProblemFormHandler(c *gin.Context) {
	c.HTML(http.StatusOK, "create_problem.html", gin.H{
		"IsLoggedIn": c.GetBool("IsLoggedIn"), "UserID": c.GetUint("UserID"),
	})
}

func createProblemHandler(c *gin.Context) {
	timeLimit, _ := strconv.Atoi(c.PostForm("time_limit"))
	memoryLimit, _ := strconv.Atoi(c.PostForm("memory_limit"))

	problemData, _ := json.Marshal(map[string]interface{}{
		"title": c.PostForm("title"), "statement": c.PostForm("statement"),
		"time_limit": timeLimit, "memory_limit": memoryLimit,
		"input": c.PostForm("input"), "output": c.PostForm("output"),
	})

	_, err := fetchAuthenticated(c, "POST", backendAPI+"/problems", bytes.NewBuffer(problemData))
	if err != nil {
		handleAuthError(c, err)
		return
	}
	c.Redirect(http.StatusFound, "/problems")
}

// Submission Handlers
func submitCodeHandler(c *gin.Context) {
	problemIDStr := c.PostForm("problem_id")
	problemID, _ := strconv.Atoi(problemIDStr)

	submissionData, _ := json.Marshal(map[string]interface{}{
		"problem_id": problemID,
		"code":       c.PostForm("code"),
	})

	_, err := fetchAuthenticated(c, "POST", backendAPI+"/submissions", bytes.NewBuffer(submissionData))
	if err != nil {
		handleAuthError(c, err)
		return
	}

	c.Redirect(http.StatusFound, "/submissions/me")
}

func mySubmissionsHandler(c *gin.Context) {
	pageStr := c.DefaultQuery("page", "1")
	page, _ := strconv.Atoi(pageStr)
	pageSize := 10

	url := fmt.Sprintf("%s/submissions/me?page=%d&pageSize=%d", backendAPI, page, pageSize)
	resp, err := fetchAuthenticated(c, "GET", url, nil)
	if err != nil {
		handleAuthError(c, err)
		return
	}
	defer resp.Body.Close()

	var submissionsResp SubmissionsResponse
	json.NewDecoder(resp.Body).Decode(&submissionsResp)

	totalPages := int(math.Ceil(float64(submissionsResp.Total) / float64(pageSize)))

	c.HTML(http.StatusOK, "my_submissions.html", gin.H{
		"IsLoggedIn": c.GetBool("IsLoggedIn"), "UserID": c.GetUint("UserID"),
		"Submissions": submissionsResp.Submissions,
		"Page":        page, "TotalPages": totalPages,
		"PrevPage": page - 1, "NextPage": page + 1,
	})
}

// User Profile Handler
func userProfileHandler(c *gin.Context) {
	userID := c.Param("id")
	resp, err := fetchAuthenticated(c, "GET", backendAPI+"/users/"+userID, nil)
	if err != nil {
		handleAuthError(c, err)
		return
	}
	defer resp.Body.Close()

	var profileResp UserProfileResponse
	json.NewDecoder(resp.Body).Decode(&profileResp)

	var successRate float64
	if profileResp.Stats.TotalSubmissions > 0 {
		successRate = (float64(profileResp.Stats.SuccessfulSubmissions) / float64(profileResp.Stats.TotalSubmissions)) * 100
	}

	c.HTML(http.StatusOK, "profile.html", gin.H{
		"IsLoggedIn": c.GetBool("IsLoggedIn"), "UserID": c.GetUint("UserID"),
		"Profile":     profileResp,
		"SuccessRate": successRate,
	})
}

// --- Helper Functions ---

// fetchAuthenticated is a wrapper for making API calls with the user's token.
func fetchAuthenticated(c *gin.Context, method, url string, body io.Reader) (*http.Response, error) {
	token, exists := c.Get("jwt_token")
	if !exists {
		return nil, errors.New("unauthenticated")
	}

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token.(string))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized {
		c.SetCookie("jwt_token", "", -1, "/", "", false, true)
		return nil, errors.New("unauthenticated")
	}
	return resp, nil
}

// handleAuthError centralizes redirection for unauthenticated users.
func handleAuthError(c *gin.Context, err error) {
	if err.Error() == "unauthenticated" {
		c.Redirect(http.StatusFound, "/login")
		return
	}
	c.String(http.StatusInternalServerError, "An unexpected error occurred: %v", err)
}
