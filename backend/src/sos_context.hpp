#pragma once
#include "json_reader.hpp"
#include <set>

// Structural preflight for context specialization. Sema remains authoritative;
// this whitelist only establishes that selecting one arm cannot introduce a
// new binding, effect, alias, or lowering mode in the specialized body.
namespace aevix_sos_context {
inline bool integer(const std::string& type) {
    return type == "int" || type == "i8" || type == "i16" || type == "i32" || type == "i64"
        || type == "u8" || type == "u16" || type == "u32" || type == "u64";
}

class ScalarArms {
    using Names = std::set<std::string>;
    unsigned remaining_ = 80;
    std::string selector_;

    bool visit() {
        if (!remaining_) return false;
        --remaining_;
        return true;
    }

    bool scalar(const Expr* expr, const Names& locals) {
        if (!expr || !visit()) return false;
        if (dynamic_cast<const Number*>(expr)) return true;
        if (auto* var = dynamic_cast<const Variable*>(expr)) return locals.count(var->name) != 0;
        if (auto* neg = dynamic_cast<const Neg*>(expr)) return scalar(neg->value.get(), locals);
        const auto operands = [&](const auto* binary) {
            return scalar(binary->left.get(), locals) && scalar(binary->right.get(), locals);
        };
        if (auto* add = dynamic_cast<const Add*>(expr)) return operands(add);
        if (auto* sub = dynamic_cast<const Sub*>(expr)) return operands(sub);
        if (auto* mul = dynamic_cast<const Mul*>(expr)) return operands(mul);
        if (auto* div = dynamic_cast<const Div*>(expr)) return operands(div);
        if (auto* mod = dynamic_cast<const Mod*>(expr)) return operands(mod);
        return false;
    }

    bool block(const Block& body, Names locals, bool requires_return) {
        if (requires_return && body.body.empty()) return false;
        for (std::size_t i = 0; i < body.body.size(); ++i) {
            const auto* stmt = body.body[i].get();
            if (!stmt || !visit()) return false;
            const bool final_return = requires_return && i + 1 == body.body.size();
            if (final_return != (stmt->kind == Stmt::Kind::Return)) return false;
            switch (stmt->kind) {
            case Stmt::Kind::Return:
                if (!stmt->return_stmt || !scalar(stmt->return_stmt->value.get(), locals)) return false;
                break;
            case Stmt::Kind::Let: {
                const auto& let = stmt->let;
                if ((!let.var_type.empty() && !integer(let.var_type)) ||
                    let.name == selector_ || !scalar(let.value.get(), locals) || !locals.insert(let.name).second)
                    return false;
                break;
            }
            case Stmt::Kind::Assign: {
                const auto* assign = stmt->assign_stmt.get();
                if (!assign) return false;
                const auto* target = dynamic_cast<const Variable*>(assign->name.get());
                if (!target || !locals.count(target->name) || !scalar(assign->value.get(), locals))
                    return false;
                if (assign->op != "=" && assign->op != "+=" && assign->op != "-=" &&
                    assign->op != "*=" && assign->op != "/=")
                    return false;
                break;
            }
            case Stmt::Kind::While: {
                const auto* loop = stmt->while_stmt.get();
                if (!loop || !loop->body || !visit()) return false;
                const auto* comparison = dynamic_cast<const CmpOp*>(loop->condition.get());
                if (!comparison || (comparison->op != "<" && comparison->op != "<=") ||
                    !scalar(comparison->left.get(), locals) ||
                    !scalar(comparison->right.get(), locals) ||
                    !block(*loop->body, locals, false))
                    return false;
                break;
            }
            default:
                return false;
            }
        }
        return true;
    }

public:
    bool eligible(const FuncDecl& fn) {
        if (!integer(fn.return_type) || fn.params.empty() || fn.params.size() > 8 ||
            fn.params.front().var_type != "bool" || fn.params.front().is_ref ||
            !fn.body || fn.body->body.size() != 1)
            return false;
        selector_ = fn.params.front().name;
        Names locals;
        for (std::size_t i = 1; i < fn.params.size(); ++i) {
            const auto& p = fn.params[i];
            if (p.is_ref || !integer(p.var_type) || p.name == fn.params.front().name ||
                !locals.insert(p.name).second)
                return false;
        }
        const auto* stmt = fn.body->body.front().get();
        const auto* branch = stmt && stmt->kind == Stmt::Kind::If ? stmt->if_stmt.get() : nullptr;
        if (!branch || !branch->then_block || !branch->else_block) return false;
        const auto* selector = dynamic_cast<const Variable*>(branch->condition.get());
        return selector && selector->name == fn.params.front().name &&
            block(*branch->then_block, locals, true) && block(*branch->else_block, locals, true);
    }
};
}
