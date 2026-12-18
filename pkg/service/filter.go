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

package service

import (
	"fmt"
	"strings"

	"github.com/SENERGY-Platform/analytics-serving/lib"
	"github.com/SENERGY-Platform/analytics-serving/pkg/config"
	"github.com/SENERGY-Platform/analytics-serving/pkg/util"
)

// splitOperatorFilter splits the Filter of FilterType operatorId into its pipeline id and operator id. ok is false
// when the filter has fewer than two parts or an empty first or second part. Further parts are ignored, as the
// export worker ignores them, so that a stored filter with more parts keeps working on an update.
//
// The order is <pipeline id>:<operator id>, as in kafka2mqtt-manager, the filter ids of process deployments and the
// exports of web-ui. analytics-flow-engine uses the opposite order <operator id>:<pipeline id> in the filterIds of
// its pipeline request, which is why callers mix them up.
func splitOperatorFilter(filter string) (pipelineId string, operatorId string, ok bool) {
	parts := strings.Split(filter, ":")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// operatorFilterAccess checks the access to the pipeline of an operatorId filter. Only when the user may not read
// the first part as a pipeline does it ask whether the first two parts are swapped: the second part a pipeline the
// user may read, the first part one of its operators. A swapped filter is rejected with an InputError, or in the
// correct mode of swappedFilterIdHandling rewritten in req.Filter. The probe only explains a denial: when it fails,
// the denial stands.
func (f *Serving) operatorFilterAccess(req *lib.ServingRequest, token string) (access bool, err error) {
	pipelineId, operatorId, ok := splitOperatorFilter(req.Filter)
	if !ok {
		return false, &InputError{Field: "Filter", Message: "The field 'Filter' must have the form '<pipeline id>:<operator id>' with both ids non-empty for the FilterType operatorId"}
	}
	hasAccess, err := f.pipelineService.UserHasPipelineAccess(pipelineId, token)
	if err != nil {
		return false, &FailedStep{Step: "could not check the access to the pipeline " + pipelineId, Cause: err}
	}
	if hasAccess {
		return true, nil
	}
	denied := fmt.Errorf("serving - user does not have the rights to access the pipeline: %w", ErrSourceAccessDenied)
	swapped, err := f.isSwappedOperatorFilter(pipelineId, operatorId, token)
	if err != nil {
		util.Logger.Warn("could not check whether the operator filter is swapped, keeping the denial", "filter", req.Filter, "error", err)
		return false, denied
	}
	if !swapped {
		return false, denied
	}
	if f.swappedFilterIdHandling != config.SwappedFilterIdCorrect {
		util.Logger.Warn("rejected a swapped operator filter", "filter", req.Filter, "handling", f.swappedFilterIdHandling)
		return false, &InputError{Field: "Filter", Message: fmt.Sprintf("Filter %q looks like \"<operator id>:<pipeline id>\"; this field expects \"<pipeline id>:<operator id>\"", req.Filter)}
	}
	// Neither id contains a colon, so the filter starts with exactly pipelineId:operatorId; further parts are kept.
	corrected := operatorId + ":" + pipelineId + req.Filter[len(pipelineId)+1+len(operatorId):]
	util.Logger.Warn("corrected a swapped operator filter", "filter", req.Filter, "handling", f.swappedFilterIdHandling, "corrected_filter", corrected)
	req.Filter = corrected
	return true, nil
}

// isSwappedOperatorFilter reports whether the user may read secondPart as a pipeline that has an operator with the
// id firstPart.
func (f *Serving) isSwappedOperatorFilter(firstPart string, secondPart string, token string) (bool, error) {
	pipeline, hasAccess, err := f.pipelineService.GetPipeline(secondPart, token)
	if err != nil {
		return false, err
	}
	if !hasAccess {
		return false, nil
	}
	for _, operator := range pipeline.Operators {
		if operator.Id == firstPart {
			return true, nil
		}
	}
	return false, nil
}
