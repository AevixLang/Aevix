package main

import (
	"encoding/json"
	"strconv"
)

// The initial proof language is deliberately small: two local declarations,
// one canonical bounded loop and a scalar return. No statement in this
// grammar can write or make a copy of the borrowed slice.
type proofNode map[string]json.RawMessage

func proofObject(raw json.RawMessage) proofNode {
	var node proofNode
	if json.Unmarshal(raw, &node) != nil {
		return nil
	}
	return node
}

func (n proofNode) text(field string) string {
	var value string
	if json.Unmarshal(n[field], &value) != nil {
		return ""
	}
	return value
}

func (n proofNode) int(field string) int {
	value, _ := strconv.Atoi(string(n[field]))
	return value
}

func (n proofNode) is(kind string, fields ...string) bool {
	if n.text("type") != kind {
		return false
	}
	for _, required := range fields {
		if n[required] == nil {
			return false
		}
	}
	for field := range n {
		if field == "type" || field == "line" || field == "col" {
			continue
		}
		allowed := false
		for _, name := range fields {
			if field == name {
				allowed = true
			}
		}
		if !allowed {
			return false
		}
	}
	return true
}

func (n proofNode) children(field string, count int) ([]proofNode, bool) {
	var children []proofNode
	err := json.Unmarshal(n[field], &children)
	return children, err == nil && children != nil && len(children) == count
}

func (n proofNode) child(key string) proofNode { return proofObject(n[key]) }
func (n proofNode) variable(name string) bool {
	return n.is("Variable", "value") && n.text("value") == name
}

func (n proofNode) number(value string) bool {
	return n.is("Number", "value") && string(n["value"]) == value
}

func (n proofNode) call(name string) (proofNode, bool) {
	if !n.is("Call", "callee", "args") || n.text("callee") != name {
		return nil, false
	}
	args, ok := n.children("args", 1)
	if !ok {
		return nil, false
	}
	return args[0], true
}

type borrowProof struct{ param, index, state string }

func (p borrowProof) scalar(n proofNode, depth int) bool {
	if depth > 64 {
		return false
	}
	switch {
	case n.variable(p.index), n.variable(p.state):
		return true
	case n.is("Number", "value"):
		_, err := strconv.ParseUint(string(n["value"]), 10, 31)
		return err == nil
	case n.is("Add", "left", "right"):
		return p.scalar(n.child("left"), depth+1) && p.scalar(n.child("right"), depth+1)
	case n.is("Index", "object", "index"):
		return n.child("object").variable(p.param) && n.child("index").variable(p.index)
	default:
		arg, ok := n.call("to_i64")
		return ok && p.scalar(arg, depth+1)
	}
}

func verifyBorrowedBody(raw json.RawMessage, param, function, file string) error {
	fail := func(n proofNode, detail string) error {
		return sourceIssue("E_BORROW", file, n.int("line"), n.int("col"), detail)
	}
	var body []proofNode
	if json.Unmarshal(raw, &body) != nil || len(body) != 4 {
		return fail(nil, "expected two scalar locals, one bounded while loop and one return")
	}
	state, index := body[0].text("name"), body[1].text("name")
	validLocal := func(name string) bool {
		return validIdentifier(name) && name != param && name != function && name != "len" && name != "to_i64"
	}
	if !validLocal(state) || !body[0].is("Let", "name", "var_type", "value") || body[0].text("var_type") != "i64" || !body[0].child("value").number("0") {
		return fail(body[0], "expected an i64 accumulator initialized to zero")
	}
	if !validLocal(index) || index == state || !body[1].is("Let", "name", "var_type", "value") || body[1].text("var_type") != "i32" || !body[1].child("value").number("0") {
		return fail(body[1], "expected a distinct i32 index initialized to zero")
	}
	loop := body[2]
	cond := loop.child("condition")
	lengthArg, lengthOK := cond.child("right").call("len")
	stmts, statementsOK := loop.children("body", 2)
	if !loop.is("While", "condition", "body") || !cond.is("CmpOp", "op", "left", "right") ||
		cond.text("op") != "<" || !cond.child("left").variable(index) || !lengthOK ||
		!lengthArg.variable(param) || !statementsOK {
		return fail(loop, "expected while (index < len(buffer)) with an update and an increment")
	}
	update, increment := stmts[0], stmts[1]
	p := borrowProof{param: param, index: index, state: state}
	if !update.is("Assign", "op", "name", "value") || update.text("op") != "+=" ||
		!update.child("name").variable(state) || !p.scalar(update.child("value"), 0) {
		return fail(update, "expected a scalar accumulator update; buffer writes, aliases and calls are not allowed")
	}
	if !increment.is("Assign", "op", "name", "value") || increment.text("op") != "+=" ||
		!increment.child("name").variable(index) || !increment.child("value").number("1") {
		return fail(increment, "expected the index to increment by one")
	}
	if !body[3].is("Return", "value") || !body[3].child("value").variable(state) {
		return fail(body[3], "expected the accumulator as the only result")
	}
	return nil
}
