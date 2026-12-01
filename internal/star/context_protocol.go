package star

import (
	"encoding/json"

	"github.com/brianuuuu/xinghe/internal/domain"
)

func contextProtocol(input domain.ContextPackInput, task domain.Task, budget int) ([]byte, string, error) {
	run := input.Run
	inquiry := run.Purpose == domain.RunPurposeInquire
	if !inquiry && run.Purpose != domain.RunPurposeExecute && run.Purpose != domain.RunPurposeReview {
		return nil, "", contextInputChanged("unsupported task context purpose")
	}
	scope := []string{}
	if input.BindingVersion > 0 {
		if run.Purpose != domain.RunPurposeExecute {
			return nil, "", contextInputChanged("purpose does not authorize a business workdir")
		}
		for _, path := range task.FileScope {
			if domain.ValidateFileScopePattern(path) != nil {
				return nil, "", contextInputChanged("invalid context file scope")
			}
			scope = append(scope, path)
		}
	}
	refs := make([]domain.ContextPackRef, 0, len(task.Inputs))
	for _, ref := range task.Inputs {
		refs = append(refs, domain.ContextPackRef(ref))
	}
	protocol := map[string]any{
		"schema_version": 1, "run_id": run.ID, "task_id": run.TaskID, "task_revision_id": run.TaskRevisionID,
		"spec_revision": run.SpecRevision, "appointment_revision_id": run.AppointmentRevisionID, "role_revision_id": input.RoleRevision.ID,
		"member_id": run.MemberID, "lease_epoch": run.LeaseEpoch, "service_generation": run.ServiceGeneration, "purpose": run.Purpose,
		"authorization_change_id": run.AuthorizationChangeID, "binding_version": input.BindingVersion, "target_submission_id": task.TargetSubmissionID,
		"input_refs": refs, "file_scope": scope, "read_only": inquiry, "budget": domain.ContextPackBudget{TokenBudget: budget},
		"events": "events/000001.json", "schema": "schema.json",
	}
	instructions := contextInstructions + `Start event numbering at 1. Copy the event identity fields from protocol.json. Use target {"type":"admin","id":"admin"} and include occurred_at, body and refs.` + "\n"
	if inquiry {
		protocol["question_file"] = "question.md"
		instructions += "Answer the authorized inquiry in question.md with report or help_block events only. Keep all task and business files read-only.\n"
	} else {
		protocol["output"], protocol["report"] = "out/result.json", "out/report.md"
		instructions += "Write out/result.json and out/report.md using the result schema. Copy its identity and baseline fields from protocol.json. Use deliver, report or help_block for events.\n"
	}
	raw, err := json.MarshalIndent(protocol, "", "  ")
	return raw, instructions, err
}

const contextSchema = `{
  "$schema":"https://json-schema.org/draft/2020-12/schema",
  "oneOf":[{"$ref":"#/$defs/result"},{"$ref":"#/$defs/event"}],
  "$defs":{
    "id":{"type":"string","minLength":1},
    "counter":{"type":"integer","minimum":1},
    "hash":{"type":"string","pattern":"^[0-9a-f]{64}$"},
    "refs":{"type":"array","items":{"type":"object","additionalProperties":false,
      "properties":{"revision_id":{"type":"string"},"submission_id":{"type":"string"},"object_hash":{"type":"string"}},
      "oneOf":[{"required":["revision_id"],"properties":{"revision_id":{"$ref":"#/$defs/id"},"submission_id":{"const":""},"object_hash":{"const":""}}},
        {"required":["submission_id"],"properties":{"revision_id":{"const":""},"submission_id":{"$ref":"#/$defs/id"},"object_hash":{"const":""}}},
        {"required":["object_hash"],"properties":{"revision_id":{"const":""},"submission_id":{"const":""},"object_hash":{"$ref":"#/$defs/hash"}}}]}},
    "artifact":{"type":"object","required":["path","sha256","size","media_type"],"additionalProperties":false,
      "properties":{"path":{"$ref":"#/$defs/id"},"sha256":{"$ref":"#/$defs/hash"},"size":{"type":"integer","minimum":0},"media_type":{"$ref":"#/$defs/id"}}},
    "result":{"type":"object","additionalProperties":false,
      "required":["schema_version","run_id","task_id","member_id","task_revision_id","spec_revision","appointment_revision_id","lease_epoch","service_generation","outcome","input_refs","report","artifacts","summary","checks","block_reason","block_evidence_refs"],
      "properties":{"schema_version":{"const":1},"run_id":{"$ref":"#/$defs/id"},"task_id":{"$ref":"#/$defs/id"},"member_id":{"$ref":"#/$defs/id"},
        "task_revision_id":{"$ref":"#/$defs/id"},"spec_revision":{"$ref":"#/$defs/counter"},"appointment_revision_id":{"$ref":"#/$defs/id"},
        "lease_epoch":{"$ref":"#/$defs/counter"},"service_generation":{"$ref":"#/$defs/counter"},
        "target_submission_id":{"type":"string"},"binding_version":{"type":"integer","minimum":0},
        "outcome":{"enum":["completed","blocked","failed"]},"input_refs":{"$ref":"#/$defs/refs"},"report":{"$ref":"#/$defs/artifact"},
        "artifacts":{"type":"array","items":{"$ref":"#/$defs/artifact"}},"summary":{"type":"string"},
        "checks":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["name","status"],
          "properties":{"name":{"$ref":"#/$defs/id"},"status":{"$ref":"#/$defs/id"},"evidence":{"type":"string"}}}},
        "block_reason":{"type":["string","null"]},"block_evidence_refs":{"$ref":"#/$defs/refs"}}},
    "event":{"type":"object","additionalProperties":false,
      "required":["schema_version","run_id","task_id","member_id","lease_epoch","service_generation","seq","kind","target","occurred_at","body","refs"],
      "properties":{"schema_version":{"const":1},"run_id":{"$ref":"#/$defs/id"},"task_id":{"$ref":"#/$defs/id"},"member_id":{"$ref":"#/$defs/id"},
        "lease_epoch":{"$ref":"#/$defs/counter"},"service_generation":{"$ref":"#/$defs/counter"},"seq":{"$ref":"#/$defs/counter"},
        "kind":{"enum":["deliver","report","help_block"]},"target":{"const":{"type":"admin","id":"admin"}},
        "occurred_at":{"type":"string","format":"date-time"},"body":{"type":"string"},"refs":{"$ref":"#/$defs/refs"}}}
  }
}
`
