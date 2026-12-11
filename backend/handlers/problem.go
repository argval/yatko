package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"

	"github.com/gin-gonic/gin"
)

// APIDocsURL is where error responses point agents and developers to fix a call.
const APIDocsURL = "https://yatko.app/about#api"

// NotFound answers unknown backend routes with an RFC 9457 problem+json body:
// a stable code, a docs link, and a request id (Vercel's x-vercel-id when present).
func NotFound(c *gin.Context) {
	requestID := c.GetHeader("X-Vercel-Id")
	if requestID == "" {
		b := make([]byte, 8)
		_, _ = rand.Read(b) // crypto/rand.Read never returns an error on supported platforms
		requestID = hex.EncodeToString(b)
	}
	c.Header("X-Request-Id", requestID)
	c.Header("Content-Type", "application/problem+json")
	c.JSON(http.StatusNotFound, gin.H{
		"type":       APIDocsURL,
		"title":      "Route not found",
		"status":     http.StatusNotFound,
		"detail":     "No Yatko endpoint matches " + c.Request.Method + " " + c.Request.URL.Path + ". Valid routes include /dl/{owner}/{repo} and /api/link/{owner}/{repo}.",
		"instance":   c.Request.URL.Path,
		"code":       "route_not_found",
		"docs":       APIDocsURL,
		"request_id": requestID,
	})
}
