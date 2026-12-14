/*
 * Copyright 2026 InfAI (CC SES)
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/SENERGY-Platform/analytics-serving/pkg/service"
	gin_mw "github.com/SENERGY-Platform/gin-middleware"
	"github.com/gin-gonic/gin"
)

func TestCollectInputErrors(t *testing.T) {
	timePath := &service.InputError{Field: "TimePath", Message: "a"}
	format := &service.InputError{Field: "TimestampFormat", Message: "b"}
	cases := []struct {
		name string
		err  error
		want map[string][]string
	}{
		{"nil", nil, map[string][]string{}},
		{"other error", errors.New("db down"), map[string][]string{}},
		{"denied source", fmt.Errorf("x: %w", service.ErrSourceAccessDenied), map[string][]string{}},
		{"single", timePath, map[string][]string{"TimePath": {"a"}}},
		{"joined", errors.Join(timePath, format), map[string][]string{"TimePath": {"a"}, "TimestampFormat": {"b"}}},
		{"joined below a wrap", fmt.Errorf("create: %w", errors.Join(timePath, errors.New("other"), format)),
			map[string][]string{"TimePath": {"a"}, "TimestampFormat": {"b"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := map[string][]string{}
			collectInputErrors(tc.err, got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// What the caller reads for an error of a create or update, through the error handler the server uses (SNRGY-3440).
// A failed step names what failed; its cause, which can carry addresses or the answers of other services, does not.
func TestRespondInstanceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cause := errors.New("Get \"http://api.import-deploy:8080/instances/i\": dial tcp 10.0.0.12:8080: connection refused")
	cases := []struct {
		name     string
		errs     []error
		answered bool
		status   int
		body     string
	}{
		{"denied source", []error{fmt.Errorf("x: %w", service.ErrSourceAccessDenied)}, true, http.StatusForbidden, MessageSourceAccessDenied},
		{"denied export", []error{fmt.Errorf("x: %w", service.ErrExportAccessDenied)}, true, http.StatusForbidden, MessageExportAccessDenied},
		{"failed step", []error{&service.FailedStep{Step: "could not check the access to the import i", Cause: cause}}, true,
			http.StatusInternalServerError, "could not check the access to the import i"},
		{"failed step below a wrap", []error{fmt.Errorf("update: %w", &service.FailedStep{Step: "could not start the export", Cause: cause})}, true,
			http.StatusInternalServerError, "could not start the export"},
		{"other error", []error{cause}, false, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var answered bool
			router := gin.New()
			router.Use(gin_mw.ErrorHandler(func(error) int { return 0 }, ", "))
			router.GET("/", func(c *gin.Context) {
				answered = respondInstanceError(c, tc.errs)
			})
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

			if answered != tc.answered {
				t.Fatalf("answered %v, want %v", answered, tc.answered)
			}
			if !tc.answered {
				return
			}
			if recorder.Code != tc.status || recorder.Body.String() != tc.body {
				t.Errorf("got %d %q, want %d %q", recorder.Code, recorder.Body.String(), tc.status, tc.body)
			}
			if strings.Contains(recorder.Body.String(), "10.0.0.12") || strings.Contains(recorder.Body.String(), "import-deploy") {
				t.Errorf("the cause reached the caller: %q", recorder.Body.String())
			}
		})
	}
}
