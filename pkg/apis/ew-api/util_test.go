/*
 * Copyright 2026 InfAI (CC SES)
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

package ew_api

import (
	"reflect"
	"testing"
)

// Every filter that worked before SNRGY-2174 keeps its identifiers, so that stored exports are published as before.
func TestGenIdentifiersOfAnOperatorFilter(t *testing.T) {
	cases := map[string][2]string{
		"pipe:op":   {"pipe", "op"},
		"pipe:op:x": {"pipe", "op"},
		"pipe:":     {"pipe", ""},
		":op":       {"", "op"},
	}
	for filter, ids := range cases {
		t.Run(filter, func(t *testing.T) {
			var identifiers []Identifier
			if err := genIdentifiers(&identifiers, TypeAnalytics, filter, "topic"); err != nil {
				t.Fatal(err)
			}
			want := []Identifier{{Key: IdentKeyPipeline, Value: ids[0]}, {Key: IdentKeyOperator, Value: ids[1]}}
			if !reflect.DeepEqual(identifiers, want) {
				t.Errorf("identifiers %+v, want %+v", identifiers, want)
			}
		})
	}
}

// SNRGY-2174: a stored filter without the operator part made the export worker panic, at startup without a recover.
func TestGenIdentifiersOfAFilterWithoutOperatorPartIsAnError(t *testing.T) {
	for _, filter := range []string{"", "pipe"} {
		t.Run(filter, func(t *testing.T) {
			var identifiers []Identifier
			if err := genIdentifiers(&identifiers, TypeAnalytics, filter, "topic"); err == nil {
				t.Errorf("no error, identifiers %+v", identifiers)
			}
			if len(identifiers) != 0 {
				t.Errorf("identifiers %+v added for a filter without operator part", identifiers)
			}
		})
	}
}
