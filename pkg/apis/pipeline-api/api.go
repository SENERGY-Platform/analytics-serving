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

package pipeline_api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/SENERGY-Platform/analytics-pipeline/lib"
	"github.com/parnurzeal/gorequest"
)

type PipelineApi struct {
	url string
}

func NewPipelineApi(url string) *PipelineApi {
	return &PipelineApi{url}
}

// UserHasPipelineAccess answers false without an error when the registry does not show the pipeline to the user,
// and an error only when it could not be asked.
func (p *PipelineApi) UserHasPipelineAccess(id string, authorization string) (hasAccess bool, err error) {
	_, hasAccess, err = p.GetPipeline(id, authorization)
	return
}

// GetPipeline loads the pipeline with its operators as the user sees it. Like UserHasPipelineAccess it answers
// hasAccess false without an error when the registry does not show the pipeline to the user.
func (p *PipelineApi) GetPipeline(id string, authorization string) (pipe lib.Pipeline, hasAccess bool, err error) {
	request := gorequest.New()
	request.Get(p.url+"/pipeline/"+id).Set("Authorization", authorization)
	resp, body, errs := request.End()
	if len(errs) > 0 {
		return pipe, false, fmt.Errorf("pipeline registry not reachable: %w", errors.Join(errs...))
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusNotFound:
		return pipe, false, nil
	default:
		return pipe, false, fmt.Errorf("pipeline registry answered %d: %s", resp.StatusCode, body)
	}
	if err = json.Unmarshal([]byte(body), &pipe); err != nil {
		return lib.Pipeline{}, false, fmt.Errorf("pipeline registry answered a pipeline that could not be parsed: %w", err)
	}
	if pipe.Id != id {
		return lib.Pipeline{}, false, nil
	}
	return pipe, true, nil
}
