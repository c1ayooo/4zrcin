package main

// IOA-native mail that was created while the target session had no live run is
// still in IOA: the harness never had an inbox to hand it to. This file supplies
// the API's prompt-injection path with exactly those records, projected through
// the same session→participant map the console view uses. Read-only: nothing is
// sent, acked, or copied into the ledger.

import (
	"errors"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/collab"
)

// nativeInbox returns the saved messages addressed to participant, oldest first.
// after is the participant's cursor: rows up to and including it are skipped, so
// a prompt only carries what it has not carried before. When the cursor can no
// longer be found (the observation log was reset, or the record no longer
// projects) the answer starts from the oldest retained record instead of hiding
// everything forever; the API still advances the cursor from what it renders.
//
// A "delivered" row is not returned: the harness handed it to a live session, so
// the control plane must not inject the same text again through the prompt.
func (h *hub) nativeInbox(k *kit, participant, after string) ([]api.NativeMessage, error) {
	participant = strings.TrimSpace(participant)
	if k == nil || k.srv == nil || participant == "" {
		return nil, nil
	}
	records, err := h.nativeIOARecords()
	if err != nil {
		if errors.Is(err, errNoIOAObserver) {
			// No observer means this instance has no IOA projection at all
			// (audit-only or a bare host). An empty inbox is the truth here, not
			// a swallowed failure.
			return nil, nil
		}
		return nil, err
	}
	filtered := make([]projectedMessage, 0)
	for _, pm := range projectMessages(k, records) {
		if pm.To == participant && pm.Status == "saved" && strings.TrimSpace(pm.Text) != "" {
			filtered = append(filtered, pm)
		}
	}
	start := 0
	if after = strings.TrimSpace(after); after != "" {
		for i, pm := range filtered {
			if pm.IOAMessageID == after {
				start = i + 1
				break
			}
		}
	}
	out := make([]api.NativeMessage, 0, len(filtered)-start)
	for _, pm := range filtered[start:] {
		out = append(out, api.NativeMessage{
			IOAMessageID: pm.IOAMessageID,
			EventID:      pm.EventID,
			From:         pm.From,
			FromTitle:    pm.FromTitle,
			To:           pm.To,
			Kind:         pm.Kind,
			Text:         pm.Text,
			CreatedAt:    pm.CreatedAt,
			InReplyTo:    pm.InReplyTo,
			ContentType:  pm.ContentType,
			FactRefs:     pm.FactRefs,
			Status:       pm.Status,
		})
	}
	return out, nil
}

// lookupNativeMessage resolves one native record by its application identity (the
// v1 envelope event id the prompt showed) or by its IOA transport id. A reply is
// written against that id and has no ledger row to resolve, so this is the reply
// path's read. Unknown ids and projection errors are both "not found": the caller
// refuses the write rather than accepting an unverifiable quote.
func (h *hub) lookupNativeMessage(k *kit, id string) (api.NativeMessage, bool) {
	id = strings.TrimSpace(id)
	if k == nil || k.srv == nil || id == "" {
		return api.NativeMessage{}, false
	}
	records, err := h.nativeIOARecords()
	if err != nil {
		return api.NativeMessage{}, false
	}
	for _, pm := range projectMessages(k, records) {
		// Only a record addressed to one of this project's participants is
		// resolvable here: the observation log is shared across projects, and an
		// id from another project must not become quotable in this one. The
		// recipient (not the sender) is the scope proof — the operator is a
		// participant of every project.
		if pm.To == "" {
			continue
		}
		if pm.EventID != id && pm.IOAMessageID != id {
			continue
		}
		return api.NativeMessage{
			IOAMessageID: pm.IOAMessageID,
			EventID:      pm.EventID,
			From:         pm.From,
			FromTitle:    pm.FromTitle,
			To:           pm.To,
			Kind:         pm.Kind,
			Text:         pm.Text,
			CreatedAt:    pm.CreatedAt,
			InReplyTo:    pm.InReplyTo,
			ContentType:  pm.ContentType,
			FactRefs:     pm.FactRefs,
			Status:       pm.Status,
		}, true
	}
	return api.NativeMessage{}, false
}

// commanderChatHistory returns the recent operator↔commander conversation from
// the IOA projection, oldest first. Unlike nativeInbox there is no cursor and
// no saved-only filter: the chat prompt renders a bounded recent window over
// both directions (the current message is excluded by the caller), and rows the
// harness delivered live are part of the conversation all the same.
// 4z: 对话轮提示词的最近对话来源（4z，2026-12-16 裁决①）。
func (h *hub) commanderChatHistory(k *kit) ([]api.NativeMessage, error) {
	if k == nil || k.srv == nil {
		return nil, nil
	}
	records, err := h.nativeIOARecords()
	if err != nil {
		if errors.Is(err, errNoIOAObserver) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]api.NativeMessage, 0)
	for _, pm := range projectMessages(k, records) {
		pair := pm.From + "->" + pm.To
		if pair != collab.OperatorID+"->"+collab.CommanderID && pair != collab.CommanderID+"->"+collab.OperatorID {
			continue
		}
		if strings.TrimSpace(pm.Text) == "" {
			continue
		}
		out = append(out, api.NativeMessage{
			IOAMessageID: pm.IOAMessageID,
			EventID:      pm.EventID,
			From:         pm.From,
			FromTitle:    pm.FromTitle,
			To:           pm.To,
			Kind:         pm.Kind,
			Text:         pm.Text,
			CreatedAt:    pm.CreatedAt,
			InReplyTo:    pm.InReplyTo,
			ContentType:  pm.ContentType,
			FactRefs:     pm.FactRefs,
			Status:       pm.Status,
		})
	}
	return out, nil
}
