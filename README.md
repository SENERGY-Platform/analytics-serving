# analytics-serving

Generate Swagger:

    swag init -g api.go -o docs -dir pkg/api --parseDependency --ot json

## Filter ids of analytics operators

An export with `FilterType` `operatorId` names the operator output in `Filter` as
`<pipeline id>:<operator id>`, the operator id being the id of the operator within the pipeline (`operators[].id`
of the pipeline registry). kafka2mqtt-manager, the filter ids of process deployments and the exports of web-ui use
the same order. The pipeline request of analytics-flow-engine uses the opposite order `<operator id>:<pipeline id>`
in `nodes[].inputs[].filterIds`, so callers mix the two up. An export with the parts swapped would receive no data.

A `Filter` with fewer than two parts or an empty first or second part is answered with 400. Further parts are
ignored, as before. When the user may not read the first part as a pipeline, but may read the second part as a
pipeline that has an operator with the id of the first part, the filter counts as swapped. The option
`swapped_filter_id_handling` (env `SWAPPED_FILTER_ID_HANDLING`) decides what happens then:

- `reject` (default, also for an empty value): 400 with a message naming the expected order.
- `correct`: the first two parts are swapped back and the export is created or updated with the corrected `Filter`.

Both log a warning with the received filter. If the pipeline registry fails while probing for swapped parts, the
request keeps its 403 and a warning is logged. Any other value of the option stops the service at startup.
