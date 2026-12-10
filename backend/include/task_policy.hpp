#pragma once
#include "json_reader.hpp"

#include <cstdint>
#include <limits>
#include <map>
#include <set>
#include <string>

namespace aevix_task_policy {
enum class Value { invalid, word, boolean };
enum class PoolArg { int_value, word_value, worker, word_ref };
inline std::vector<PoolArg> pool_args(const std::string& name) {
    using A = PoolArg;
    if (name == "task_pool_open" || name == "task_cancel") return {A::int_value,A::int_value};
    if (name == "task_submit_i64") return {A::int_value,A::worker,A::word_value};
    if (name == "task_take_i64") return {A::int_value,A::int_value,A::word_ref};
    if (name == "task_pool_close") return {A::int_value};
    return {};
}
struct Locals {
    std::map<std::string, Value> names;
    std::set<std::string> readonly;
};
inline Value scalar(const std::string& ty) {
    if (ty == "i64") return Value::word;
    if (ty == "bool") return Value::boolean;
    return Value::invalid;
}
inline const Number* literal(const std::shared_ptr<Expr>& x) {
    return dynamic_cast<const Number*>(x.get());
}
inline const Variable* variable(const std::shared_ptr<Expr>& x) {
    return dynamic_cast<const Variable*>(x.get());
}
inline const Number* integer_literal(const std::shared_ptr<Expr>& x) {
    if (auto* n = literal(x)) return n;
    auto* c = dynamic_cast<const Call*>(x.get());
    return c && c->callee == "to_i64" && c->args.size() == 1 && c->explicit_ref_args.empty()
        ? literal(c->args[0]) : nullptr;
}
inline Value expression(const std::shared_ptr<Expr>& e, const Locals& scope, unsigned depth=0) {
    if (!e || depth > 64) return Value::invalid;
    if (auto* n = literal(e))
        return n->value <= (uint64_t)INT64_MAX ? Value::word : Value::invalid;
    if (dynamic_cast<Bool*>(e.get())) return Value::boolean;
    if (auto* v = variable(e)) {
        auto it=scope.names.find(v->name);
        return it==scope.names.end() ? Value::invalid : it->second;
    }
    auto get=[&](auto& x){ return expression(x,scope,depth+1); };
    auto words=[&](const auto* n){ return get(n->left)==Value::word && get(n->right)==Value::word; };
    if (auto* n=dynamic_cast<const Add*>(e.get())) return words(n)?Value::word:Value::invalid;
    if (auto* n=dynamic_cast<const Sub*>(e.get())) return words(n)?Value::word:Value::invalid;
    if (auto* n=dynamic_cast<const Mul*>(e.get())) return words(n)?Value::word:Value::invalid;
    auto safe_div=[&](const auto* n) {
        auto* rhs=integer_literal(n->right);
        return rhs && rhs->value > 0 && rhs->value <= (uint64_t)INT32_MAX && words(n);
    };
    if (auto* n=dynamic_cast<const Div*>(e.get())) return safe_div(n)?Value::word:Value::invalid;
    if (auto* n=dynamic_cast<const Mod*>(e.get())) return safe_div(n)?Value::word:Value::invalid;
    if (auto* n=dynamic_cast<const Neg*>(e.get())) return get(n->value)==Value::word?Value::word:Value::invalid;
    if (auto* n=dynamic_cast<const CmpOp*>(e.get())) return words(n)?Value::boolean:Value::invalid;
    if (auto* n=dynamic_cast<const Not*>(e.get())) return get(n->value)==Value::boolean?Value::boolean:Value::invalid;
    if (auto* n=dynamic_cast<const And*>(e.get())) return get(n->left)==Value::boolean && get(n->right)==Value::boolean?Value::boolean:Value::invalid;
    if (auto* n=dynamic_cast<const Or*>(e.get())) return get(n->left)==Value::boolean && get(n->right)==Value::boolean?Value::boolean:Value::invalid;
    if (auto* c=dynamic_cast<const Call*>(e.get()))
        if (c->callee=="to_i64" && c->args.size()==1 && c->explicit_ref_args.empty() && get(c->args[0])==Value::word) return Value::word;
    return Value::invalid;
}

inline bool block(const Block& b, Locals scope, unsigned nesting=0) {
    if (nesting>20) return false;
    for (const auto& ptr:b.body) {
        if (!ptr) return false;
        const auto& s=*ptr;
        if (s.kind==Stmt::Kind::Let) {
            const Value type=scalar(s.let.var_type);
            if(type==Value::invalid || expression(s.let.value,scope)!=type ||
                !scope.names.emplace(s.let.name,type).second) return false;
        } else if (s.kind==Stmt::Kind::Assign) {
            if(!s.assign_stmt) return false;
            const auto& a=*s.assign_stmt;
            auto* lhs=variable(a.name);
            auto it=lhs?scope.names.find(lhs->name):scope.names.end();
            if (it==scope.names.end() || scope.readonly.count(lhs->name) ||
                expression(a.value,scope)!=it->second) return false;
            if(a.op!="=" && (it->second!=Value::word || (a.op!="+=" && a.op!="-=" && a.op!="*="))) return false;
        } else if (s.kind==Stmt::Kind::Return) {
            if (!s.return_stmt || expression(s.return_stmt->value,scope)!=Value::word) return false;
        } else if (s.kind==Stmt::Kind::If) {
            const auto i=s.if_stmt;
            if(!i || !i->then_block || expression(i->condition,scope)!=Value::boolean) return false;
            if (!block(*i->then_block,scope,nesting+1) || (i->else_block && !block(*i->else_block,scope,nesting+1))) return false;
        } else {
            // Loops are intentionally refused until their teardown/termination
            // budget is proven; they are not made safe merely by local storage.
            return false;
        }
    }
    return true;
}

inline bool admits(const FuncDecl& f) {
    if (f.params.size()!=1 || f.params[0].is_ref || f.params[0].var_type!="i64" ||
        f.return_type!="i64" || !f.body || f.body->body.empty()) return false;
    const auto& last=f.body->body.back();
    if (!last || last->kind!=Stmt::Kind::Return) return false;
    Locals scope;
    scope.names.emplace(f.params[0].name,Value::word);
    return block(*f.body,scope);
}
}
