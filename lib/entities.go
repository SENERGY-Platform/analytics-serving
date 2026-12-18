/*
 * Copyright 2025 InfAI (CC SES)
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

package lib

type Response struct {
	Message string `json:"message,omitempty" validate:"required"`
}

// ServingRequest limits every stored string to its varchar(255) column; max counts runes, as PostgreSQL counts
// characters.
type ServingRequest struct {
	FilterType string `json:"FilterType,omitempty" validate:"required,oneof=deviceId operatorId import_id"`
	// Filter names the source the FilterType selects: for deviceId the device id, for import_id the import id, for
	// operatorId the output of an analytics operator as <pipeline id>:<operator id>, the operator id being the id of
	// the operator within the pipeline. analytics-flow-engine uses the opposite order <operator id>:<pipeline id> in
	// the filterIds of its pipeline request.
	Filter           string                `json:"Filter,omitempty" validate:"required,max=255"`
	Name             string                `json:"Name,omitempty" validate:"required,max=255"`
	EntityName       string                `json:"EntityName,omitempty" validate:"required,max=255"`
	ServiceName      string                `json:"ServiceName,omitempty" validate:"required,max=255"`
	Description      string                `json:"Description,omitempty" validate:"max=255"`
	Topic            string                `json:"Topic,omitempty" validate:"required,max=255"`
	TimePath         string                `json:"TimePath,omitempty" validate:"max=255"`
	TimePrecision    string                `json:"TimePrecision,omitempty" validate:"max=255"`
	Generated        bool                  `json:"generated,omitempty"`
	Offset           string                `json:"Offset,omitempty" validate:"required,max=255"`
	ForceUpdate      bool                  `json:"ForceUpdate,omitempty"`
	Values           []ServingRequestValue `json:"Values,omitempty" validate:"dive"`
	ExportDatabaseID string                `json:"ExportDatabaseID,omitempty" validate:"max=255"`
	TimestampFormat  string                `json:"TimestampFormat,omitempty" validate:"max=255"`
	TimestampUnique  bool                  `json:"TimestampUnique,omitempty"`
}

type ServingRequestValue struct {
	Name string `json:"Name,omitempty" validate:"max=255"`
	Type string `json:"Type,omitempty" validate:"max=255"`
	Path string `json:"Path,omitempty" validate:"max=255"`
	Tag  bool   `json:"Tag"`
}

type InstancesResponse struct {
	Total     int64     `json:"total,omitempty"`
	Count     int       `json:"count,omitempty"`
	Instances Instances `json:"instances,omitempty"`
}

type ExportDatabaseRequest struct {
	Name          string `json:"Name" validate:"required"`
	Description   string `json:"Description"`
	Type          string `json:"Type" validate:"required"`
	Deployment    string `json:"deployment" validate:"required"`
	Url           string `json:"Url" validate:"required"`
	EwFilterTopic string `json:"EwFilterTopic" validate:"required"`
	Public        bool   `json:"Public"`
}
