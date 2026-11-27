package httpx

import (
	"encoding/json"
	"net/http"
)

// Response represents a standard API response
type Response struct {
	Success bool        `json:"success"`
	Data    interface{} `json:"data,omitempty"`
	Error   string      `json:"error,omitempty"`
	Message string      `json:"message,omitempty"`
	// Pagination is set by WriteList on every list endpoint. It is omitted
	// for single-resource and error responses.
	Pagination *Pagination `json:"pagination,omitempty"`
}

// WriteJSON writes a JSON response
func WriteJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

// WriteSuccess writes a success response
func WriteSuccess(w http.ResponseWriter, status int, data interface{}) {
	WriteJSON(w, status, Response{
		Success: true,
		Data:    data,
	})
}

// WriteError writes an error response
func WriteError(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, Response{
		Success: false,
		Error:   message,
	})
}

// WriteList writes a paginated collection response. Every GET that returns
// rows rather than a single resource must use this so clients always find
// {limit, offset, total} alongside the data.
func WriteList(w http.ResponseWriter, status int, data interface{}, pagination Pagination) {
	WriteJSON(w, status, Response{
		Success:    true,
		Data:       data,
		Pagination: &pagination,
	})
}

// WriteUnauthorized writes a 401 (not logged in).
func WriteUnauthorized(w http.ResponseWriter) {
	WriteError(w, http.StatusUnauthorized, "authentication required")
}

// WriteForbidden writes a 403 (logged in, but missing a permission).
func WriteForbidden(w http.ResponseWriter, code string) {
	WriteError(w, http.StatusForbidden, "permission denied: "+code)
}

// WriteNotFound writes a 404.
func WriteNotFound(w http.ResponseWriter, entity string) {
	WriteError(w, http.StatusNotFound, entity+" not found")
}

// WriteBadRequest writes a 400.
func WriteBadRequest(w http.ResponseWriter, message string) {
	WriteError(w, http.StatusBadRequest, message)
}

// WriteInternalError writes a 500 without leaking the underlying error.
func WriteInternalError(w http.ResponseWriter) {
	WriteError(w, http.StatusInternalServerError, "internal server error")
}
