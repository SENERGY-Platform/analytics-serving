/*
 * Copyright 2018 InfAI (CC SES)
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package import_deploy_api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/parnurzeal/gorequest"
)

type ImportDeployApi struct {
	url string
}

func NewImportDeployApi(url string) *ImportDeployApi {
	return &ImportDeployApi{url}
}

// UserHasImportAccess answers false without an error when import-deploy does not show the import to the user,
// and an error only when it could not be asked.
func (i *ImportDeployApi) UserHasImportAccess(id string, authorization string) (hasAccess bool, err error) {
	request := gorequest.New()
	request.Get(i.url+"/instances/"+id).Set("Authorization", authorization)
	resp, body, errs := request.End()
	if len(errs) > 0 {
		return false, fmt.Errorf("import-deploy not reachable: %w", errors.Join(errs...))
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusForbidden, http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("import-deploy answered %d: %s", resp.StatusCode, body)
	}
}
