// ============================================================================
// Aevix Backend: JSON AST Reader
//
// This module implements the logic to read the AST exported by the frontend
// in JSON format and deserialize it into the C++ AST representation.
// ============================================================================
#include "json_reader.hpp"
#include <cstdint>
#include <fstream>
#include <iostream>
#include <stdexcept>

// Version of the frontend -> backend AST JSON schema. The frontend stamps
// every ast.json with this value; anything else is rejected up front.
constexpr int SCHEMA_VERSION = 9;

static std::shared_ptr<Expr> parse_expr(const json& j);

/**
 * Recursively parses a JSON expression into a corresponding AST Expr node.
 */
static std::shared_ptr<Expr> parse_expr_inner(const json& j) {
    if (!j.contains("type")) return nullptr;

    const std::string type = j["type"];

    if (type == "Number") {
        auto num = std::make_shared<Number>();
        num->value = j["value"];
        return num;
    }
    else if (type == "Float") {
        auto fl = std::make_shared<Float>();
        fl->value = j["value"];
        return fl;
    }
    else if (type == "Bool") {
        auto b = std::make_shared<Bool>();
        b->value = j["value"];
        return b;
    }
    else if (type == "String") {
        auto s = std::make_shared<String>();
        s->value = j["value"];
        return s;
    }
    else if (type == "Variable") {
        auto var = std::make_shared<Variable>();
        var->name = j["value"];
        return var;
    }
    else if (type == "ArrayLit") {
        auto al = std::make_shared<ArrayLit>();
        for (const auto& e : j["elements"]) {
            al->elements.push_back(parse_expr(e));
        }
        return al;
    }
    else if (type == "Index") {
        auto ix = std::make_shared<Index>();
        ix->object = parse_expr(j["object"]);
        ix->index = parse_expr(j["index"]);
        return ix;
    }
    else if (type == "Add") {
        auto add = std::make_shared<Add>();
        add->left = parse_expr(j["left"]);
        add->right = parse_expr(j["right"]);
        return add;
    }
    else if (type == "Sub") {
        auto sub = std::make_shared<Sub>();
        sub->left = parse_expr(j["left"]);
        sub->right = parse_expr(j["right"]);
        return sub;
    }
    else if (type == "Mul") {
        auto mul = std::make_shared<Mul>();
        mul->left = parse_expr(j["left"]);
        mul->right = parse_expr(j["right"]);
        return mul;
    }
    else if (type == "Div") {
        auto div = std::make_shared<Div>();
        div->left = parse_expr(j["left"]);
        div->right = parse_expr(j["right"]);
        return div;
    }
    else if (type == "Mod") {
        auto mod = std::make_shared<Mod>();
        mod->left = parse_expr(j["left"]);
        mod->right = parse_expr(j["right"]);
        return mod;
    }
    else if (type == "Neg") {
        auto neg = std::make_shared<Neg>();
        neg->value = parse_expr(j["value"]);
        return neg;
    }
    else if (type == "CmpOp") {
        auto cmp = std::make_shared<CmpOp>();
        cmp->op = j["op"];
        cmp->left = parse_expr(j["left"]);
        cmp->right = parse_expr(j["right"]);
        return cmp;
    }
    else if (type == "And") {
        auto a = std::make_shared<And>();
        a->left = parse_expr(j["left"]);
        a->right = parse_expr(j["right"]);
        return a;
    }
    else if (type == "Or") {
        auto o = std::make_shared<Or>();
        o->left = parse_expr(j["left"]);
        o->right = parse_expr(j["right"]);
        return o;
    }
    else if (type == "Not") {
        auto n = std::make_shared<Not>();
        n->value = parse_expr(j["value"]);
        return n;
    }
    else if (type == "Call") {
        auto c = std::make_shared<Call>();
        c->callee = j["callee"];
        for (const auto& arg : j["args"]) {
            c->args.push_back(parse_expr(arg));
        }
        if (auto markers = j.find("explicit_ref_args"); markers != j.end()) {
            if (!markers->is_array())
                throw std::runtime_error("explicit_ref_args must be an array of argument indices");
            for (const auto& marker : *markers) {
                if (!marker.is_number_unsigned())
                    throw std::runtime_error("explicit_ref_args index must be a nonnegative integer");
                const auto index = marker.get<std::uint64_t>();
                if (index >= c->args.size() ||
                    (!c->explicit_ref_args.empty() && index <= c->explicit_ref_args.back())) {
                    throw std::runtime_error("explicit_ref_args indices must be in range and strictly increasing");
                }
                if (!c->args[index])
                    throw std::runtime_error("explicit_ref_args index must refer to an expression");
                c->explicit_ref_args.push_back(static_cast<std::size_t>(index));
            }
        }
        return c;
    }
    else if (type == "MemberAccess") {
        auto m = std::make_shared<MemberAccess>();
        m->object = parse_expr(j["object"]);
        m->member = j["member"];
        return m;
    }
    else if (type == "StructLiteral") {
        auto s = std::make_shared<StructLiteral>();
        s->name = j["name"];
        for (const auto& arg : j["args"]) {
            s->args.push_back(parse_expr(arg));
        }
        if (!j.contains("field_names")) {
            std::cerr << "❌ StructLiteral is missing field_names" << std::endl;
            exit(1);
        }
        for (const auto& fn : j["field_names"]) {
            s->field_names.push_back(fn.get<std::string>());
        }
        if (s->field_names.size() != s->args.size()) {
            std::cerr << "❌ StructLiteral has " << s->field_names.size()
                      << " field_names for " << s->args.size() << " args" << std::endl;
            exit(1);
        }
        return s;
    }
    else if (type == "New") {
        auto n = std::make_shared<New>();
        n->base = j["base"];
        n->size = parse_expr(j["size"]);
        return n;
    }
    else if (type == "Propagate") {
        auto propagation = std::make_shared<Propagate>();
        propagation->operand = parse_expr(j.at("operand"));
        if (!propagation->operand)
            throw std::runtime_error("missing or invalid operand for '?'");
        return propagation;
    }
    else if (type == "MatchExpr") {
        auto m = std::make_shared<MatchExpr>();
        m->scrutinee = parse_expr(j["scrutinee"]);
        for (const auto& c : j["cases"]) {
            MatchExprCase mc;
            mc.value = parse_expr(c["value"]);
            mc.body = parse_expr(c["body"]);
            m->cases.push_back(mc);
        }
        if (j.contains("default_body") && !j["default_body"].is_null())
            m->default_body = parse_expr(j["default_body"]);
        return m;
    }

    return nullptr;
}

static std::shared_ptr<Expr> parse_expr(const json& j) {
    auto node = parse_expr_inner(j);
    if (node && j.contains("line") && j.contains("col")) {
        node->line = j["line"];
        node->col = j["col"];
    }
    return node;
}

/**
 * Parses a single JSON statement into a C++ Stmt object.
 */
static std::shared_ptr<Stmt> parse_stmt(const json& j);

/**
 * Parses a JSON block (list of statements) into a C++ Block object.
 */
static std::shared_ptr<Block> parse_block(const json& j) {
    auto block = std::make_shared<Block>();
    for (const auto& inner : j) {
        auto stmt = parse_stmt(inner);
        if (stmt) block->body.push_back(stmt);
    }
    return block;
}

/**
 * Parses a single JSON statement into a C++ Stmt object.
 */
static std::shared_ptr<Stmt> parse_stmt(const json& j) {
    if (!j.contains("type")) return nullptr;

    const std::string type = j["type"];
    auto stmt = std::make_shared<Stmt>();

    if (type == "Let") {
        stmt->kind = Stmt::Kind::Let;
        stmt->let.name = j["name"];
        stmt->let.value = parse_expr(j["value"]);
        if (j.contains("var_type") && !j["var_type"].is_null()) {
            stmt->let.var_type = j["var_type"];
        }
    }
    else if (type == "Hot") {
        stmt->kind = Stmt::Kind::Hot;
        for (const auto& inner : j["body"]) {
            auto child = parse_stmt(inner);
            if (child) stmt->hot.body.push_back(child);
        }
    }
    else if (type == "Epoch") {
        stmt->kind = Stmt::Kind::Epoch;
        for (const auto& inner : j["body"]) {
            auto child = parse_stmt(inner);
            if (child) stmt->epoch.body.push_back(child);
        }
    }
    else if (type == "Print") {
        stmt->kind = Stmt::Kind::Print;
        for (const auto& a : j["args"]) {
            stmt->print.args.push_back(parse_expr(a));
        }
    }
    else if (type == "If") {
        stmt->kind = Stmt::Kind::If;
        auto if_stmt = std::make_shared<If>();
        if_stmt->condition = parse_expr(j["condition"]);
        if_stmt->then_block = parse_block(j["then_body"]);
        if (j.contains("else_body") && !j["else_body"].is_null()) {
            if_stmt->else_block = parse_block(j["else_body"]);
        }
        stmt->if_stmt = if_stmt;
    }
    else if (type == "Match") {
        stmt->kind = Stmt::Kind::Match;
        auto m = std::make_shared<Match>();
        m->scrutinee = parse_expr(j["scrutinee"]);
        for (const auto& c : j["cases"]) {
            MatchCase mc;
            mc.value = parse_expr(c["value"]);
            mc.body = parse_block(c["body"]);
            m->cases.push_back(mc);
        }
        if (j.contains("default_body") && !j["default_body"].is_null()) {
            m->default_body = parse_block(j["default_body"]);
        }
        stmt->match_stmt = m;
    }
    else if (type == "While") {
        stmt->kind = Stmt::Kind::While;
        auto w = std::make_shared<While>();
        w->condition = parse_expr(j["condition"]);
        w->body = parse_block(j["body"]);
        stmt->while_stmt = w;
    }
    else if (type == "For") {
        stmt->kind = Stmt::Kind::For;
        auto f = std::make_shared<For>();
        if (j.contains("init") && !j["init"].is_null()) {
            f->init = parse_stmt(j["init"]);
        }
        if (j.contains("condition") && !j["condition"].is_null()) {
            f->condition = parse_expr(j["condition"]);
        }
        if (j.contains("step") && !j["step"].is_null()) {
            f->step = parse_stmt(j["step"]);
        }
        f->body = parse_block(j["body"]);
        stmt->for_stmt = f;
    }
    else if (type == "ForIn") {
        stmt->kind = Stmt::Kind::ForIn;
        auto fi = std::make_shared<ForIn>();
        fi->var = j["var"].get<std::string>();
        fi->iterable = parse_expr(j["iterable"]);
        fi->body = parse_block(j["body"]);
        stmt->for_in_stmt = fi;
    }
    else if (type == "Break") {
        stmt->kind = Stmt::Kind::Break;
    }
    else if (type == "Continue") {
        stmt->kind = Stmt::Kind::Continue;
    }
    else if (type == "Return") {
        stmt->kind = Stmt::Kind::Return;
        auto r = std::make_shared<Return>();
        if (j.contains("value") && !j["value"].is_null()) {
            r->value = parse_expr(j["value"]);
        }
        stmt->return_stmt = r;
    }
    else if (type == "Assign") {
        stmt->kind = Stmt::Kind::Assign;
        auto a = std::make_shared<Assign>();
        a->name = parse_expr(j["name"]);
        a->value = parse_expr(j["value"]);
        if (j.contains("op") && !j["op"].is_null()) {
            a->op = j["op"];
        }
        stmt->assign_stmt = a;
    }
    else if (type == "FuncDecl") {
        stmt->kind = Stmt::Kind::FuncDecl;
        auto fd = std::make_shared<FuncDecl>();
        fd->name = j["name"];
        for (const auto& p : j["params"]) {
            Param param;
            param.name = p["name"];
            if (p.contains("var_type") && !p["var_type"].is_null()) {
                param.var_type = p["var_type"];
            }
            if (p.contains("is_ref") && p["is_ref"].is_boolean()) {
                param.is_ref = p["is_ref"];
            }
            fd->params.push_back(param);
        }
        if (j.contains("return_type") && !j["return_type"].is_null()) {
            fd->return_type = j["return_type"];
        }
        fd->body = parse_block(j["body"]);
        stmt->func_decl = fd;
    }
    else if (type == "Defer") {
        stmt->kind = Stmt::Kind::Defer;
        stmt->deferred_call = std::dynamic_pointer_cast<Call>(parse_expr(j.at("call")));
        if (!stmt->deferred_call) throw std::runtime_error("Defer node requires a Call");
    }
    else if (type == "Call") {
        stmt->kind = Stmt::Kind::CallStmt;
        stmt->call_stmt = std::dynamic_pointer_cast<Call>(parse_expr(j));
    }
    else if (type == "StructDecl") {
        stmt->kind = Stmt::Kind::StructDecl;
        auto sd = std::make_shared<StructDecl>();
        sd->name = j["name"];
        for (const auto& f : j["fields"]) {
            StructField field;
            field.name = f["name"];
            if (f.contains("var_type") && !f["var_type"].is_null()) {
                field.var_type = f["var_type"];
            }
            sd->fields.push_back(field);
        }
        stmt->struct_decl = sd;
    }
    else if (type == "EnumDecl") {
        stmt->kind = Stmt::Kind::EnumDecl;
        auto ed = std::make_shared<EnumDecl>();
        ed->name = j["name"];
        for (const auto& v : j["variants"]) {
            if (v.is_string()) {
                ed->variants.push_back(v.get<std::string>());
                ed->payload_types.emplace_back();
                continue;
            }
            if (!v.is_object() || v.size() != 2 ||
                !v.contains("name") || !v["name"].is_string() ||
                !v.contains("payloadType") || !v["payloadType"].is_string()) {
                throw std::runtime_error("invalid enum payload descriptor");
            }
            const auto name = v["name"].get<std::string>();
            const auto payload = v["payloadType"].get<std::string>();
            if (name.empty() || payload.empty())
                throw std::runtime_error("empty enum variant name or payload type");
            ed->variants.push_back(name);
            ed->payload_types.push_back(payload);
        }
        stmt->enum_decl = ed;
    }
    else {
        return nullptr;
    }

    if (j.contains("line") && j.contains("col")) {
        stmt->line = j["line"];
        stmt->col = j["col"];
    }
    return stmt;
}

Program parse_json(const std::string& filename) {
    std::ifstream file(filename);
    if (!file.is_open()) {
        std::cerr << "❌ Cannot open JSON file: " << filename << std::endl;
        exit(1);
    }

    json data;
    file >> data;

    // Refuse ASTs exported by a different frontend version rather than
    // failing on the first incompatible node.
    if (!data.contains("schemaVersion") ||
        data["schemaVersion"].get<int>() != SCHEMA_VERSION) {
        std::string got = "(missing)";
        if (data.contains("schemaVersion") && data["schemaVersion"].is_number_integer()) {
            got = std::to_string(data["schemaVersion"].get<int>());
        }
        std::cerr << "❌ Unsupported AST schema version " << got
                  << " (expected " << SCHEMA_VERSION << ")" << std::endl;
        exit(1);
    }

    Program program;
    for (const auto& stmt : data["body"]) {
        auto s = parse_stmt(stmt);
        if (s) program.body.push_back(s);
    }

    return program;
}
