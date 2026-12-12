#pragma once
#include "ast.hpp"
#include "ast_copy.hpp"
#include "lock.hpp"
#include "parser.hpp"
#include "lexer.hpp"
#include <cstdlib>
#include <fstream>
#include <sstream>
#include <filesystem>
#include <set>
#include <unordered_map>
#include <functional>

namespace aevix {

class ImportError : public std::runtime_error {
public:
    using std::runtime_error::runtime_error;

    ImportError(const std::string& message, const std::string& source, int line, int column)
        : std::runtime_error(message), source(source), line(line), column(column) {}

    std::string source;
    int line = 0;
    int column = 0;
};

// ============================================================================
// Declaration renaming for namespaced imports
// ============================================================================
// A module imported as `alias` is flattened with every exported declaration
// renamed to `alias__name`; its internal references are rewritten the same way
// so it keeps calling its own symbols. The importing module's own
// `alias.name` references are rewritten afterwards from the exported map.

using RenameFn = std::function<std::string(const std::string&)>;

inline bool is_decl_stmt(const StmtPtr& s) {
    return std::holds_alternative<FuncDecl>(s->node) ||
           std::holds_alternative<StructDecl>(s->node) ||
           std::holds_alternative<EnumDecl>(s->node);
}

inline void rename_type(const RenameFn& fn, std::string& name) {
    if (name.empty()) return;
    if (auto application = read_applied_type(name)) {
        const auto mapped = fn(name);
        if (!mapped.empty()) {
            name = mapped;
            return;
        }
        if (!is_builtin_sum(application->kind)) {
            const auto nominal = fn(application->kind);
            if (!nominal.empty()) application->kind = nominal;
        }
        for (auto& arg : application->arguments) rename_type(fn, arg);
        name = application->spelling();
        return;
    }
    size_t bracket = name.find('[');
    std::string base = bracket == std::string::npos ? name : name.substr(0, bracket);
    std::string rest = bracket == std::string::npos ? "" : name.substr(bracket);
    std::string mapped = fn(base);
    if (!mapped.empty()) name = mapped + rest;
}

inline void rename_type(const RenameFn& fn, std::optional<std::string>& name) {
    if (name) rename_type(fn, *name);
}

inline void rename_expr(ExprPtr& e, const RenameFn& fn);

inline void rename_expr_node(ExprVariant& node, const RenameFn& fn) {
    if (std::holds_alternative<Variable>(node)) {
        return; // bare values are never renamed: a local may shadow a decl
    } else if (auto* a = std::get_if<ArrayLit>(&node)) {
        for (auto& el : a->elements) rename_expr(el, fn);
    } else if (auto* n = std::get_if<NewExpr>(&node)) {
        rename_type(fn, n->base_type);
        rename_expr(n->size, fn);
    } else if (auto* c = std::get_if<Call>(&node)) {
        if (read_applied_type(c->callee)) {
            rename_type(fn, c->callee);
        } else {
            std::string mapped = fn(c->callee);
            if (!mapped.empty()) c->callee = mapped;
            else if (const auto dot = c->callee.rfind('.'); dot != std::string::npos) {
                std::string owner = c->callee.substr(0, dot);
                rename_type(fn, owner);
                c->callee = owner + c->callee.substr(dot);
            }
        }
        for (auto& arg : c->args) rename_expr(arg, fn);
    } else if (auto* m = std::get_if<MemberAccess>(&node)) {
        if (auto* v = std::get_if<Variable>(&m->object->node)) {
            std::string qualified = v->name + "." + m->member;
            std::string mapped = fn(qualified);
            if (!mapped.empty()) {
                node = Variable{mapped};
                return;
            }
            rename_type(fn, v->name);
            return;
        }
        rename_expr(m->object, fn);
    } else if (auto* i = std::get_if<Index>(&node)) {
        rename_expr(i->object, fn);
        rename_expr(i->index, fn);
    } else if (auto* s = std::get_if<StructLiteral>(&node)) {
        rename_type(fn, s->name);
        for (auto& arg : s->args) rename_expr(arg, fn);
    } else if (auto* p = std::get_if<Propagate>(&node)) {
        rename_expr(p->operand, fn);
    } else if (auto* u = std::get_if<UnaryMinus>(&node)) {
        rename_expr(u->operand, fn);
    } else if (auto* l = std::get_if<LogicalNot>(&node)) {
        rename_expr(l->operand, fn);
    } else if (auto* b = std::get_if<Add>(&node)) {
        rename_expr(b->left, fn); rename_expr(b->right, fn);
    } else if (auto* b = std::get_if<Sub>(&node)) {
        rename_expr(b->left, fn); rename_expr(b->right, fn);
    } else if (auto* b = std::get_if<Mul>(&node)) {
        rename_expr(b->left, fn); rename_expr(b->right, fn);
    } else if (auto* b = std::get_if<Div>(&node)) {
        rename_expr(b->left, fn); rename_expr(b->right, fn);
    } else if (auto* b = std::get_if<Mod>(&node)) {
        rename_expr(b->left, fn); rename_expr(b->right, fn);
    } else if (auto* c = std::get_if<CmpOp>(&node)) {
        rename_expr(c->left, fn); rename_expr(c->right, fn);
    } else if (auto* b = std::get_if<And>(&node)) {
        rename_expr(b->left, fn); rename_expr(b->right, fn);
    } else if (auto* b = std::get_if<Or>(&node)) {
        rename_expr(b->left, fn); rename_expr(b->right, fn);
    } else if (auto* m = std::get_if<MatchExpr>(&node)) {
        rename_expr(m->scrutinee, fn);
        for (auto& c : m->cases) { rename_expr(c.value, fn); rename_expr(c.body, fn); }
        if (m->default_body) rename_expr(*m->default_body, fn);
    }
}

inline void rename_expr(ExprPtr& e, const RenameFn& fn) {
    if (!e) return;
    rename_expr_node(e->node, fn);
}

inline void rename_stmts(std::vector<StmtPtr>& body, const RenameFn& fn);

inline void rename_stmt(StmtPtr& s, const RenameFn& fn) {
    if (auto* l = std::get_if<Let>(&s->node)) {
        rename_expr(l->value, fn);
        rename_type(fn, l->var_type);
    } else if (auto* h = std::get_if<Hot>(&s->node)) {
        rename_stmts(h->body, fn);
    } else if (auto* e = std::get_if<Epoch>(&s->node)) {
        rename_stmts(e->body, fn);
    } else if (auto* p = std::get_if<Print>(&s->node)) {
        for (auto& a : p->args) rename_expr(a, fn);
    } else if (auto* i = std::get_if<If>(&s->node)) {
        rename_expr(i->condition, fn);
        rename_stmts(i->then_body, fn);
        if (i->else_body) rename_stmts(*i->else_body, fn);
    } else if (auto* w = std::get_if<While>(&s->node)) {
        rename_expr(w->condition, fn);
        rename_stmts(w->body, fn);
    } else if (auto* f = std::get_if<For>(&s->node)) {
        if (f->init) rename_stmt(*f->init, fn);
        if (f->condition) rename_expr(*f->condition, fn);
        if (f->step) rename_stmt(*f->step, fn);
        rename_stmts(f->body, fn);
    } else if (auto* f = std::get_if<ForIn>(&s->node)) {
        rename_expr(f->iterable, fn);
        rename_stmts(f->body, fn);
    } else if (auto* r = std::get_if<Return>(&s->node)) {
        if (r->value) rename_expr(*r->value, fn);
    } else if (auto* a = std::get_if<Assign>(&s->node)) {
        rename_expr(a->target, fn);
        rename_expr(a->value, fn);
    } else if (auto* m = std::get_if<Match>(&s->node)) {
        rename_expr(m->scrutinee, fn);
        for (auto& c : m->cases) {
            rename_expr(c.value, fn);
            rename_stmts(c.body, fn);
        }
        if (m->default_body) rename_stmts(*m->default_body, fn);
    } else if (auto* f = std::get_if<FuncDecl>(&s->node)) {
        std::string mapped = fn(f->name);
        if (!mapped.empty()) f->name = mapped;
        RenameFn function_scope = [&](const std::string& name) -> std::string {
            if (std::find(f->type_parameters.begin(), f->type_parameters.end(), name)
                != f->type_parameters.end()) return "";
            return fn(name);
        };
        for (auto& p : f->params) rename_type(function_scope, p.var_type);
        rename_type(function_scope, f->return_type);
        rename_stmts(f->body, function_scope);
    } else if (auto* st = std::get_if<StructDecl>(&s->node)) {
        std::string mapped = fn(st->name);
        if (!mapped.empty()) st->name = mapped;
        RenameFn field_scope = [&](const std::string& name) -> std::string {
            if (std::find(st->type_parameters.begin(), st->type_parameters.end(), name)
                != st->type_parameters.end()) return "";
            return fn(name);
        };
        for (auto& field : st->fields) rename_type(field_scope, field.var_type);
    } else if (auto* e = std::get_if<EnumDecl>(&s->node)) {
        std::string mapped = fn(e->name);
        if (!mapped.empty()) e->name = mapped;
        for (auto& variant : e->variants)
            rename_type(fn, variant.payload);
    } else if (auto* d = std::get_if<Defer>(&s->node)) {
        rename_expr(d->call, fn);
    } else if (auto* e = std::get_if<Expr>(&s->node)) {
        rename_expr_node(e->node, fn);
    }
}

inline void rename_stmts(std::vector<StmtPtr>& body, const RenameFn& fn) {
    for (auto& s : body) rename_stmt(s, fn);
}

// Instantiate explicit applications in the resolved program, then visit the
// generated bodies in insertion order. Intern before visiting a body so
// same-type recursion does not generate another specialization.
inline void materialize_user_generics(Program& program) {
    struct Template {
        StmtPtr original;
        std::string path;
    };
    std::unordered_map<std::string, Template> templates;
    std::vector<StmtPtr> body;
    std::vector<std::string> sources;
    std::vector<std::pair<StmtPtr, std::string>> generated;
    std::set<std::string> seen;
    for (std::size_t i = 0; i < program.body.size(); ++i) {
        const auto& stmt = program.body[i];
        const auto* record = std::get_if<StructDecl>(&stmt->node);
        const auto* function = std::get_if<FuncDecl>(&stmt->node);
        const std::string* name = nullptr;
        if (record && !record->type_parameters.empty()) name = &record->name;
        if (function && !function->type_parameters.empty()) name = &function->name;
        if (name) {
            if (!templates.emplace(*name, Template{stmt, program.sources[i]}).second)
                throw ImportError("duplicate generic declaration " + *name, program.sources[i], stmt->line, stmt->col);
        } else {
            body.push_back(stmt);
            sources.push_back(program.sources[i]);
        }
    }

    auto visit = [&](StmtPtr stmt, const std::string& source, const GenericOrigin* parent) {
        RenameFn intern = [&](const std::string& spelling) -> std::string {
            const auto application = read_applied_type(spelling);
            if (!application || is_builtin_sum(application->kind)) return "";
            const auto fail = [&](const std::string& message) {
                throw ImportError(message, source, stmt->line, stmt->col);
            };
            const auto it = templates.find(application->kind);
            if (it == templates.end()) fail("unknown generic declaration " + application->kind);
            const auto& input = it->second;
            const auto* record = std::get_if<StructDecl>(&input.original->node);
            const auto* function = std::get_if<FuncDecl>(&input.original->node);
            const auto& parameters = record ? record->type_parameters : function->type_parameters;
            const auto origin_note = " (declared at " + input.path + ":" +
                std::to_string(input.original->line) + ":" + std::to_string(input.original->col) + ")";
            if (application->arguments.size() != parameters.size())
                fail("wrong number of type arguments for " + application->kind +
                     ": expected " + std::to_string(parameters.size()) + ", got " +
                     std::to_string(application->arguments.size()) + origin_note);
            BuiltinSum identity{record ? "Record" : "Function", {application->kind}};
            for (const auto& arg : application->arguments) identity.arguments.push_back(arg);
            const auto internal = identity.internal_name();
            if (!seen.insert(internal).second) return internal;
            if (seen.size() > 128)
                fail("generic specialization limit exceeded (maximum 128)" + origin_note);
            GenericOrigin context{
                internal, spelling,
                parent ? parent->use_path : source,
                parent ? parent->use_line : stmt->line,
                parent ? parent->use_col : stmt->col,
                input.path, input.original->line, input.original->col
            };
            program.generic_origins.push_back(std::move(context));
            RenameFn substitute = [&](const std::string& type) -> std::string {
                for (std::size_t i = 0; i < parameters.size(); ++i)
                    if (type == parameters[i]) return application->arguments[i];
                return "";
            };
            if (record) {
                auto concrete = *record;
                concrete.name = internal;
                concrete.type_parameters.clear();
                for (auto& field : concrete.fields) {
                    if (read_applied_type(field.var_type)) fail("nested generic record fields are not supported" + origin_note);
                    rename_type(substitute, field.var_type);
                    if (field.var_type.find("][") != std::string::npos)
                        fail("substitution produced a multidimensional field" + origin_note);
                }
                generated.emplace_back(std::make_shared<Stmt>(Stmt{
                    std::move(concrete), stmt->line, stmt->col}), source);
            } else {
                auto concrete = input.original;
                detach_ast(concrete);
                auto& decl = std::get<FuncDecl>(concrete->node);
                decl.name = internal;
                decl.type_parameters.clear();
                rename_stmt(concrete, substitute);
                generated.emplace_back(std::move(concrete), input.path);
            }
            return internal;
        };
        rename_stmt(stmt, intern);
    };
    for (std::size_t i = 0; i < body.size(); ++i) visit(body[i], sources[i], nullptr);
    for (std::size_t i = 0; i < generated.size(); ++i) {
        auto [stmt, source] = generated[i];
        const auto parent = program.generic_origins.at(i);
        visit(stmt, source, &parent);
        body.push_back(std::move(stmt));
        sources.push_back(std::move(source));
    }
    program.body = std::move(body);
    program.sources = std::move(sources);
}

inline void materialize_builtin_sums(Program& program) {
    std::set<std::string> seen;
    std::vector<std::pair<StmtPtr, std::string>> generated;
    for (std::size_t i = 0; i < program.body.size(); ++i) {
        const auto& original = program.body[i];
        RenameFn intern = [&](const std::string& spelling) -> std::string {
            const auto sum = read_builtin_sum(spelling);
            if (!sum) return "";
            const auto internal = sum->internal_name();
            if (seen.insert(internal).second) {
                EnumDecl declaration;
                declaration.name = internal;
                if (sum->kind == "Option") {
                    declaration.variants = {{"None", {}}, {"Some", sum->arguments[0]}};
                } else {
                    declaration.variants = {{"Ok", sum->arguments[0]}, {"Err", sum->arguments[1]}};
                }
                auto stmt = std::make_shared<Stmt>(Stmt{
                    std::move(declaration), original->line, original->col});
                generated.emplace_back(std::move(stmt), program.sources[i]);
            }
            return internal;
        };
        rename_stmt(program.body[i], intern);
    }
    for (auto& [stmt, source] : generated) {
        program.body.push_back(std::move(stmt));
        program.sources.push_back(std::move(source));
    }
}

class ImportResolver {
public:
    // Where `std:` resolves from. The toolchain sets this from its own
    // layout; leaving it empty means only $AEVIX_STDLIB is consulted.
    std::string stdlib_dir_;

    static Program parse_file(const std::string& path) {
        std::ifstream file(path);
        if (!file) throw ImportError("Cannot open file: " + path);

        std::ostringstream input;
        input << file.rdbuf();
        const std::string code = input.str();
        try {
            Lexer lexer(code);
            Parser parser(lexer.tokenize());
            return parser.parse();
        } catch (const SourceError& e) {
            std::istringstream lines(code);
            std::string line;
            for (int i = 0; i < e.line; ++i) {
                if (!std::getline(lines, line)) {
                    line.clear();
                    break;
                }
            }
            std::string caret;
            for (int i = 0; i + 1 < e.col; ++i) {
                caret += i < static_cast<int>(line.size()) && line[i] == '\t' ? '\t' : ' ';
            }
            throw std::runtime_error(path + ": " + e.what() + " at line " +
                                     std::to_string(e.line) + ", column " +
                                     std::to_string(e.col) + "\n  " + line + "\n  " + caret + "^");
        }
    }

    Program load(const std::string& path) {
        if (!std::filesystem::exists(path)) {
            throw ImportError("file not found: " + path);
        }
        std::string real_path = std::filesystem::canonical(path).string();
        std::vector<std::string> stack;
        std::set<std::string> loaded;
        std::set<const Stmt*> checked;
        std::unordered_map<const Stmt*, std::string> sources;
        std::unordered_map<std::string, std::pair<std::string, std::string>> origins; // name -> (kind, file)
        Program prog;
        next_private_scope_ = 0;
        prog.body = visit(real_path, stack, loaded, origins, checked, sources, true);
        for (const auto& stmt : prog.body) prog.sources.push_back(sources.at(stmt.get()));
        return prog;
    }

private:
    std::size_t next_private_scope_ = 0;

    static const std::string* decl_name(const StmtPtr& s) {
        if (const auto* f = std::get_if<FuncDecl>(&s->node)) return &f->name;
        if (const auto* st = std::get_if<StructDecl>(&s->node)) return &st->name;
        if (const auto* e = std::get_if<EnumDecl>(&s->node)) return &e->name;
        return nullptr;
    }

    // Hide top-level private declarations and the dependencies of an opted-in
    // module after all its own imports have been resolved. Mangled names
    // cannot be written in source and won't appear in an alias's public map.
    void hide_unexported(std::vector<StmtPtr>& stmts, const std::set<const Stmt*>& local_exports,
                         const std::string& path, std::size_t scope) {
        std::set<std::string> names;
        std::unordered_map<std::string, std::string> private_names;
        for (const auto& stmt : stmts) {
            const auto* name = decl_name(stmt);
            if (!name || name->starts_with("$Private$")) continue;
            if (!names.insert(*name).second)
                throw ImportError("duplicate module declaration " + *name, path, stmt->line, stmt->col);
            if (!local_exports.count(stmt.get()))
                private_names.emplace(*name, "$Private$" + std::to_string(scope) + "$" + *name);
        }
        for (const auto& stmt : stmts) {
            if (!local_exports.count(stmt.get())) continue;
            const auto* function = std::get_if<FuncDecl>(&stmt->node);
            const auto* record = std::get_if<StructDecl>(&stmt->node);
            const auto* enumeration = std::get_if<EnumDecl>(&stmt->node);
            const std::vector<std::string> empty;
            const auto& parameters = function ? function->type_parameters : record ? record->type_parameters : empty;
            RenameFn check_public_type = [&](const std::string& type) -> std::string {
                if (std::find(parameters.begin(), parameters.end(), type) != parameters.end()) return "";
                if (private_names.count(type) || type.starts_with("$Private$"))
                    throw ImportError("public declaration uses non-exported type " + type, path, stmt->line, stmt->col);
                return "";
            };
            // Walk a copy: only inspect type positions, never body names.
            if (function) {
                for (const auto& param : function->params) {
                    auto type = param.var_type;
                    rename_type(check_public_type, type);
                }
                auto result = function->return_type;
                rename_type(check_public_type, result);
            }
            if (record) {
                for (const auto& field : record->fields) {
                    auto type = field.var_type;
                    rename_type(check_public_type, type);
                }
            }
            if (enumeration) {
                for (const auto& variant : enumeration->variants) {
                    auto type = variant.payload;
                    rename_type(check_public_type, type);
                }
            }
        }
        RenameFn lookup = [&](const std::string& name) -> std::string {
            const auto it = private_names.find(name);
            return it == private_names.end() ? "" : it->second;
        };
        rename_stmts(stmts, lookup);
    }

    // prefix_module renames a module's exported declarations to `<alias>__<name>`
    // and rewrites the module's internal references, so it keeps calling its own
    // symbols after composition.
    void prefix_module(std::vector<StmtPtr>& decls, const std::string& alias,
                       std::unordered_map<std::string, std::string>& exported) {
        for (const auto& s : decls) {
            const auto* name = decl_name(s);
            if (name && !name->starts_with("$Private$")) exported[*name] = alias + "__" + *name;
        }
        RenameFn fn = [&](const std::string& n) -> std::string {
            auto it = exported.find(n);
            return it == exported.end() ? "" : it->second;
        };
        rename_stmts(decls, fn);
    }

    // rewrite_qualified resolves `alias.name` references in the importing
    // module, using the exported map recorded for that alias.
    void rewrite_qualified(std::vector<StmtPtr>& stmts,
        const std::unordered_map<std::string, std::unordered_map<std::string, std::string>>& nsmap) {
        if (nsmap.empty()) return;
        RenameFn fn = [&](const std::string& qualified) -> std::string {
            size_t dot = qualified.find('.');
            if (dot == std::string::npos) return "";
            std::string alias = qualified.substr(0, dot);
            std::string rest = qualified.substr(dot + 1);
            auto a = nsmap.find(alias);
            if (a == nsmap.end()) return "";
            auto m = a->second.find(rest);
            return m == a->second.end() ? "" : m->second;
        };
        rename_stmts(stmts, fn);
    }

    std::vector<StmtPtr> visit(const std::string& path, std::vector<std::string>& stack,
                               std::set<std::string>& loaded,
                               std::unordered_map<std::string, std::pair<std::string, std::string>>& origins,
                               std::set<const Stmt*>& checked,
                               std::unordered_map<const Stmt*, std::string>& sources, bool is_main) {
        std::string real = std::filesystem::canonical(path).string();

        // Circular check
        for (auto& s : stack) {
            if (s == real) {
                std::string chain;
                for (size_t i = stack.size() - 1; i < stack.size(); i--) {
                    if (!chain.empty()) chain += " -> ";
                    chain += std::filesystem::path(stack[i]).filename().string();
                }
                chain += " -> " + std::filesystem::path(real).filename().string();
                throw ImportError("circular import detected: " + chain);
            }
        }

        Program prog = parse_file(real);
        check_nested_imports(prog, real);

        std::set<const Stmt*> local_exports;
        for (const auto& stmt : prog.body) {
            if (stmt->public_declaration) local_exports.insert(stmt.get());
        }
        const bool strict_exports = !local_exports.empty();
        const auto scope = strict_exports ? ++next_private_scope_ : 0;
        // A strict module owns its imported copies. A flat import elsewhere
        // must not skip a file just because a strict dependency used it.
        std::set<std::string> private_loaded;
        std::set<const Stmt*> private_checked;
        std::unordered_map<std::string, std::pair<std::string, std::string>> private_origins;
        auto& scope_loaded = strict_exports ? private_loaded : loaded;
        auto& scope_checked = strict_exports ? private_checked : checked;
        auto& scope_origins = strict_exports ? private_origins : origins;

        stack.push_back(real);
        std::vector<StmtPtr> own;
        std::unordered_map<std::string, std::unordered_map<std::string, std::string>> nsmap;
        std::string dir = std::filesystem::path(real).parent_path().string();

        for (auto& s : prog.body) {
            if (auto* imp = std::get_if<Import>(&s->node)) {
                try {
                    std::string sub = resolve_import(imp->spec, dir, real);
                    std::string sub_real = std::filesystem::canonical(sub).string();
                    if (imp->alias.empty()) {
                        if (scope_loaded.count(sub_real)) continue;
                        std::vector<StmtPtr> decls = visit(sub, stack, scope_loaded, scope_origins, scope_checked, sources, false);
                        scope_loaded.insert(sub_real);
                        for (auto& d : decls) {
                            check_name_conflict(d, sub_real, scope_origins, scope_checked);
                            own.push_back(d);
                        }
                    } else {
                        std::vector<StmtPtr> decls = visit(sub, stack, scope_loaded, scope_origins, scope_checked, sources, false);
                        std::unordered_map<std::string, std::string> exported;
                        prefix_module(decls, imp->alias, exported);
                        nsmap[imp->alias] = exported;
                        for (auto& d : decls) {
                            check_name_conflict(d, sub_real, scope_origins, scope_checked);
                            own.push_back(d);
                        }
                    }
                } catch (const ImportError& error) {
                    // A nested import already identifies the actual failing edge.
                    if (!error.source.empty()) throw;
                    throw ImportError(error.what(), real, s->line, s->col);
                }
            } else if (is_decl_stmt(s)) {
                // Imported declarations are checked by the caller after any
                // alias prefixing; only the main file's own decls are final here.
                if (is_main) check_name_conflict(s, real, scope_origins, scope_checked);
                sources.emplace(s.get(), real);
                own.push_back(s);
            } else if (is_main) {
                // top-level statements from the main file are kept
                sources.emplace(s.get(), real);
                own.push_back(s);
            }
        }

        stack.pop_back();
        rewrite_qualified(own, nsmap);
        if (strict_exports) hide_unexported(own, local_exports, real, scope);
        return own;
    }

    void check_name_conflict(const StmtPtr& s, const std::string& file,
                             std::unordered_map<std::string, std::pair<std::string, std::string>>& origins,
                             std::set<const Stmt*>& checked) {
        // Nested levels hand the same node to every caller; validate it once.
        if (!checked.insert(s.get()).second) return;
        std::string name;
        std::string kind;
        if (auto* f = std::get_if<FuncDecl>(&s->node)) { name = f->name; kind = "FuncDecl"; }
        else if (auto* st = std::get_if<StructDecl>(&s->node)) { name = st->name; kind = "StructDecl"; }
        else if (auto* en = std::get_if<EnumDecl>(&s->node)) { name = en->name; kind = "EnumDecl"; }
        if (name.empty()) return;

        auto it = origins.find(name);
        if (it != origins.end() && it->second.second != file) {
            throw ImportError("name conflict: '" + name + "' is defined in both '" +
                std::filesystem::path(it->second.second).filename().string() + "' and '" +
                std::filesystem::path(file).filename().string() + "'");
        }
        origins[name] = {kind, file};
    }

    void check_nested_imports(const Program& prog, const std::string& file) {
        for (auto& s : prog.body) {
            // Top-level imports are fine; check INSIDE statement bodies
            if (auto* f = std::get_if<FuncDecl>(&s->node)) {
                check_imports_in_body(f->body, file);
            } else if (auto* h = std::get_if<Hot>(&s->node)) {
                check_imports_in_body(h->body, file);
            } else if (auto* e = std::get_if<Epoch>(&s->node)) {
                check_imports_in_body(e->body, file);
            } else if (auto* i = std::get_if<If>(&s->node)) {
                check_imports_in_body(i->then_body, file);
                if (i->else_body) check_imports_in_body(*i->else_body, file);
            } else if (auto* w = std::get_if<While>(&s->node)) {
                check_imports_in_body(w->body, file);
            } else if (auto* fo = std::get_if<For>(&s->node)) {
                check_imports_in_body(fo->body, file);
            } else if (auto* fi = std::get_if<ForIn>(&s->node)) {
                check_imports_in_body(fi->body, file);
            }
        }
    }

    void check_imports_in_body(const std::vector<StmtPtr>& body, const std::string& file) {
        for (auto& s : body) {
            if (std::holds_alternative<Import>(s->node)) {
                throw ImportError("import is only allowed at the top level of a file: '" +
                    std::filesystem::path(file).filename().string() + "'", file, s->line, s->col);
            }
        }
    }

    std::string resolve_import(const std::string& spec, const std::string& from_dir, const std::string& importer) {
        std::string trimmed = spec;
        // trim whitespace
        while (!trimmed.empty() && trimmed.front() == ' ') trimmed.erase(trimmed.begin());
        while (!trimmed.empty() && trimmed.back() == ' ') trimmed.pop_back();

        if (trimmed.substr(0, 4) == "std:") {
            return resolve_std(trimmed.substr(4), importer);
        }

        if (std::filesystem::path(trimmed).is_absolute()) {
            std::string cand = candidate("", trimmed);
            if (!cand.empty()) return cand;
            throw ImportError("module '" + trimmed + "' not found (imported from " +
                              displayName(importer) + "; searched " + trimmed + ")");
        }

        if (trimmed.find(':') != std::string::npos) {
            return resolve_package(trimmed, from_dir, importer);
        }

        return resolve_path(trimmed, from_dir, importer);
    }

    // resolve_std maps `std:<module>` onto a file in the standard library.
    // The std ships *with* the toolchain rather than through aevix.lock: a user
    // never declares it as a dependency, and a version mismatch between the
    // compiler and its own std is not a state we can be in.
    std::string resolve_std(const std::string& module, const std::string& importer) {
        std::vector<std::string> bases;
        const char* env = std::getenv("AEVIX_STDLIB");
        if (env && *env) bases.push_back(env);
        if (!stdlib_dir_.empty()) bases.push_back(stdlib_dir_);

        for (auto& base : bases) {
            std::string cand = candidate(base, module);
            if (!cand.empty()) return cand;
        }

        std::string what = module.empty() ? "std" : ("std:" + module);
        throw ImportError("standard library module '" + what + "' not found (imported from " +
            displayName(importer) + "; searched " + std::to_string(bases.size()) +
            " location(s))");
    }

    std::string displayName(const std::string& p) {
        return std::filesystem::path(p).filename().string();
    }

    // find_lock walks up from `start` looking for aevix.lock, mirroring the
    // package manager's own project-root detection. Returns false if none is
    // found; outPath is then left untouched.
    bool find_lock(const std::string& start, std::string& outPath) {
        std::string d = std::filesystem::canonical(start).string();
        while (true) {
            std::string p = d + "/aevix.lock";
            if (std::filesystem::is_regular_file(p)) {
                outPath = p;
                return true;
            }
            auto parent = std::filesystem::path(d).parent_path().string();
            if (parent == d) return false;
            d = parent;
        }
    }

    // resolve_package implements the read-only half of the package contract:
    // it maps `name:module` onto a directory pinned in aevix.lock and resolves
    // the module inside it. The compiler never writes the lock — that is the
    // package manager's job.
    std::string resolve_package(const std::string& spec, const std::string& from_dir, const std::string& importer) {
        auto colon = spec.find(':');
        std::string name = spec.substr(0, colon);
        std::string module = spec.substr(colon + 1);

        std::string lockPath;
        if (!find_lock(from_dir, lockPath)) {
            throw ImportError("package '" + name + "' not found (imported from " +
                displayName(importer) + "): project has no aevix.lock; initialize it "
                "with the package manager (e.g. 'aevix-pm init')");
        }
        lock::Json data;
        try {
            data = lock::load(lockPath);
        } catch (const std::exception& e) {
            throw ImportError("cannot read aevix.lock: " + std::string(e.what()));
        }
        std::string lockdir = std::filesystem::path(lockPath).parent_path().string();

        const lock::Json* deps = data.get("dependencies");
        const lock::Json* dep = deps ? deps->get(name) : nullptr;
        if (!dep) {
            throw ImportError("package '" + name + "' is not in aevix.lock (imported from " +
                displayName(importer) + "); add it with the package manager (e.g. 'aevix-pm add " +
                name + "')");
        }

        std::string pkgdir;
        std::string path = dep->getString("path");
        if (!path.empty()) {
            // A relative path in the lock is relative to the lock's own directory.
            pkgdir = std::filesystem::path(path).is_absolute() ? path : (lockdir + "/" + path);
        } else {
            std::string version = dep->getString("version");
            if (version.empty()) {
                throw ImportError("package '" + name + "' in aevix.lock has no version or path");
            }
            const char* home = std::getenv("HOME");
            pkgdir = std::string(home ? home : "") + "/.aevix/pkg/" + name + "@" + version;
        }

        std::string cand = candidate(pkgdir, module);
        if (cand.empty()) {
            throw ImportError("module '" + module + "' not found in package '" + name +
                "' (imported from " + displayName(importer) + "; pkg dir: " + pkgdir + ")");
        }
        return cand;
    }

    std::string resolve_path(const std::string& spec, const std::string& from_dir, const std::string& importer) {
        // Search: same dir, project lib/, then AEVIX_PATH
        std::vector<std::string> bases = {from_dir};

        // Find project root (walk up looking for aevix.toml or aevix.lock)
        std::string project = find_project_root(from_dir);
        bases.push_back(project + "/lib");

        const char* env = std::getenv("AEVIX_PATH");
        if (env) {
            std::istringstream ss(env);
            std::string entry;
            while (std::getline(ss, entry, ':')) {
                if (!entry.empty()) bases.push_back(entry);
            }
        }

        for (auto& base : bases) {
            std::string cand = candidate(base, spec);
            if (!cand.empty()) return cand;
        }

        std::string searched;
        for (const auto& base : bases) {
            if (!searched.empty()) searched += ", ";
            searched += base;
        }
        throw ImportError("module '" + spec + "' not found (imported from " +
            std::filesystem::path(importer).filename().string() + "; searched " + searched + ")");
    }

    std::string candidate(const std::string& base, const std::string& spec) {
        std::string p = base.empty() ? spec : base + "/" + spec;
        if (std::filesystem::is_regular_file(p)) return std::filesystem::canonical(p).string();
        if (!spec.ends_with(".aev") && std::filesystem::is_regular_file(p + ".aev"))
            return std::filesystem::canonical(p + ".aev").string();
        if (std::filesystem::is_directory(p) && std::filesystem::is_regular_file(p + "/lib.aev"))
            return std::filesystem::canonical(p + "/lib.aev").string();
        return "";
    }

    std::string find_project_root(const std::string& start) {
        std::string d = std::filesystem::canonical(start);
        while (true) {
            if (std::filesystem::is_regular_file(d + "/aevix.toml") ||
                std::filesystem::is_regular_file(d + "/aevix.lock"))
                return d;
            auto parent = std::filesystem::path(d).parent_path().string();
            if (parent == d) return std::filesystem::canonical(start);
            d = parent;
        }
    }
};

} // namespace aevix
