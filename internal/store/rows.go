package store

import (
	"encoding/json"
	"fmt"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/scope"
)

func appendRow(db *DB, kind string, raw []byte) error {
	switch kind {
	case "document":
		var v model.Document
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Documents = append(db.Documents, v)
	case "notebook":
		var v model.Notebook
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Notebooks = append(db.Notebooks, v)
	case "route":
		var v model.RouteCheckpoint
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Routes = append(db.Routes, v)
	case "instruction":
		var v model.Instruction
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Instructions = append(db.Instructions, v)
	case "fact":
		var v model.Fact
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Facts = append(db.Facts, v)
	case "intent":
		var v model.Intent
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Intents = append(db.Intents, v)
	case "evidence":
		var v model.Evidence
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Evidence = append(db.Evidence, v)
	case "goal":
		var v model.Goal
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Goals = append(db.Goals, v)
	case "review":
		var v model.Review
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Reviews = append(db.Reviews, v)
	case "run":
		var v model.Run
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Runs = append(db.Runs, v)
	case "playbook":
		var v model.Playbook
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Playbooks = append(db.Playbooks, v)
	case "operator_request":
		var v model.OperatorRequest
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.OperatorRequests = append(db.OperatorRequests, v)
	case "message":
		var v model.Message
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Messages = append(db.Messages, v)
	case "action":
		var v model.ExternalAction
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Actions = append(db.Actions, v)
	case "shell":
		var v model.Shell
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Shells = append(db.Shells, v)
	case "scan_job":
		var v model.ScanJob
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.ScanJobs = append(db.ScanJobs, v)
	case "retest":
		var v model.Retest
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Retests = append(db.Retests, v)
	case "scope_rules":
		var v scope.ScopeRulesRow
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.ScopeRules = append(db.ScopeRules, v)
	case "egress_proxy":
		var v scope.EgressRow
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Egress = append(db.Egress, v)
	default:
		return fmt.Errorf("unknown ledger row %s", kind)
	}
	return nil
}
