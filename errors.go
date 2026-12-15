package wecombot

import "fmt"

// APIError reports a nonzero error code returned by the robot API.
type APIError struct {
	Code int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("wecombot: API error %d", e.Code)
}

// HTTPError reports a non-2xx HTTP response status.
type HTTPError struct {
	StatusCode int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("wecombot: HTTP status %d", e.StatusCode)
}
