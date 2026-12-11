#pragma once

#include "ast.hpp"

namespace aevix {

// The parsed AST has shared ownership. Independent specializations must not
// let in-place name substitution affect the template or another specialization.
template <class Node> void detach_ast(Node& node);
inline void detach_ast(ExprPtr& expr);
inline void detach_ast(StmtPtr& stmt);

template <class T> void detach_ast(std::vector<T>& list) {
    for (auto& item : list) detach_ast(item);
}
template <class T> void detach_ast(std::optional<T>& item) {
    if (item) detach_ast(*item);
}
template <class... T> void detach_ast(std::variant<T...>& item) {
    std::visit([](auto& node) { detach_ast(node); }, item);
}

inline void detach_ast(ExprPtr& expr) {
    if (!expr) return;
    expr = std::make_shared<Expr>(*expr);
    detach_ast(expr->node);
}

inline void detach_ast(StmtPtr& stmt) {
    if (!stmt) return;
    stmt = std::make_shared<Stmt>(*stmt);
    detach_ast(stmt->node);
}

template <class Node> void detach_ast(Node& node) {
    // All owning member names in ast.hpp. Plain scalars/strings are already
    // value-copied; vectors, optionals and variants propagate to their items.
    #define AEVIX_DETACH(member) if constexpr (requires { node.member; }) detach_ast(node.member)
    AEVIX_DETACH(node);
    AEVIX_DETACH(elements);
    AEVIX_DETACH(size);
    AEVIX_DETACH(args);
    AEVIX_DETACH(object);
    AEVIX_DETACH(index);
    AEVIX_DETACH(operand);
    AEVIX_DETACH(left);
    AEVIX_DETACH(right);
    AEVIX_DETACH(value);
    AEVIX_DETACH(body);
    AEVIX_DETACH(scrutinee);
    AEVIX_DETACH(cases);
    AEVIX_DETACH(default_body);
    AEVIX_DETACH(condition);
    AEVIX_DETACH(then_body);
    AEVIX_DETACH(else_body);
    AEVIX_DETACH(init);
    AEVIX_DETACH(step);
    AEVIX_DETACH(iterable);
    AEVIX_DETACH(target);
    AEVIX_DETACH(call);
    #undef AEVIX_DETACH
}

} // namespace aevix
