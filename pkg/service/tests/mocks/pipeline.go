/*
 * Copyright 2024 InfAI (CC SES)
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package mocks

import "github.com/SENERGY-Platform/analytics-pipeline/lib"

type Pipeline struct{}

func (this Pipeline) UserHasPipelineAccess(id string, authorization string) (bool, error) {
	return true, nil
}

func (this Pipeline) GetPipeline(id string, authorization string) (lib.Pipeline, bool, error) {
	return lib.Pipeline{Id: id}, true, nil
}
