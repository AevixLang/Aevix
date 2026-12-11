// ============================================================
// Aevix Sema — single source of truth for static checks.
//
// Consumes the frontend's ast.json (schema v6) and enforces the
// type/scoping rules of the memory model before codegen runs.
// Exit code: 0 on success, 1 when any diagnostic was emitted.
// ============================================================
#include "json_reader.hpp"
#include "builtin_sum_name.hpp"
#include "diagnostic.hpp"
#include "conversions.hpp"
#include "native_signatures.hpp"
#include "task_policy.hpp"

#include <filesystem>
#include <fstream>
#include <iostream>
#include <map>
#include <set>
#include <string>
#include <vector>

// ---------------------------------------------------------------------------
// Declared symbols
// ---------------------------------------------------------------------------

struct SemaFn {
    std::vector<Param> params;
    std::string return_type; // "" for void functions
    std::set<int> escaping_params; // indices of params that escape to outer scope
    int line = 0;                  // first declaration site (collision reporting)
    int col = 0;
};

struct GenericDiagnosticOrigin {
    std::string spelling;
    std::string use_path, decl_path;
    int use_line = 0, use_col = 0, decl_line = 0, decl_col = 0;
};

using GenericOrigins = std::map<std::string, GenericDiagnosticOrigin>;

static std::string origin_location(const std::string& path, int line, int col) {
    return path + ":" + std::to_string(line) + ":" + std::to_string(col);
}


struct SemaStruct {
    std::vector<StructField> fields;
    int line = 0;
    int col = 0;
};

struct SemaEnum {
    std::vector<std::string> variants;
    int line = 0;
    int col = 0;
};


// ---------------------------------------------------------------------------
// Type classification for fixed-width types
//
// Numeric types carry an implicit width and signedness. "int" and "float" are
// legacy aliases for "i32" and "f64" that behave identically in every rule.
// ---------------------------------------------------------------------------

static bool is_signed_int(const std::string& t) {
    return t == "int" || t == "i8" || t == "i16" || t == "i32" || t == "i64";
}

static bool is_unsigned_int(const std::string& t) {
    return t == "u8" || t == "u16" || t == "u32" || t == "u64";
}

static bool is_int_type(const std::string& t) {
    return is_signed_int(t) || is_unsigned_int(t);
}

static bool is_float_type(const std::string& t) {
    return t == "float" || t == "f32" || t == "f64";
}

static bool is_numeric(const std::string& t) {
    return is_int_type(t) || is_float_type(t);
}

// Width in bits: int == i32, float == f64.
static int int_bits(const std::string& t) {
    if (t == "i16" || t == "u16") return 16;
    if (t == "i32" || t == "u32" || t == "int") return 32;
    if (t == "i64" || t == "u64") return 64;
    return 8; // i8/u8
}

static int float_bits(const std::string& t) {
    return t == "f32" ? 32 : 64; // float/f64
}

// The result type of an arithmetic op, or "" when the operand kinds clash.
static std::string common_numeric(const std::string& a, const std::string& b) {
    if (a == b) return a;
    if (is_float_type(a)) return is_float_type(b) ? (float_bits(a) >= float_bits(b) ? a : b) : a;
    if (is_float_type(b)) return b;
    if (is_int_type(a) && is_int_type(b)) {
        if (is_signed_int(a) != is_signed_int(b)) return ""; // mixed signedness
        return int_bits(a) >= int_bits(b) ? a : b;
    }
    return "";
}

// True when the value of `src` may be implicitly widened into `dest`.
// Narrowing is never implicit; only compile-time constants may shrink (see
// constant_fits / assignable_expr).
static bool numeric_convertible(const std::string& src, const std::string& dest) {
    if (!is_numeric(src) || !is_numeric(dest)) return false;
    if (is_float_type(src) && is_float_type(dest))
        return float_bits(dest) >= float_bits(src);
    if (is_int_type(src) && is_float_type(dest)) return true; // any int -> any float
    if (is_int_type(src) && is_int_type(dest)) {
        if (is_signed_int(src) != is_signed_int(dest)) return false;
        return int_bits(dest) >= int_bits(src);
    }
    return false; // float -> int is never implicit
}

// True when the integer constant `v` (sign `negated`) fits in `dest`.
static bool int_const_fits(const std::string& dest, unsigned long long v, bool negated) {
    if (!is_int_type(dest)) return true;
    const int bits = int_bits(dest);
    if (is_unsigned_int(dest)) {
        if (negated) return false;
        return bits == 64 || v <= ((1ULL << bits) - 1);
    }
    // Signed: magnitude up to 2^(bits-1) (i32 min), or 2^(bits-1)-1 when
    // positive (i32 max).
    const unsigned long long limit = (bits == 64)
        ? (negated ? 0x8000000000000000ULL : 0x7FFFFFFFFFFFFFFFULL)
        : ((unsigned long long)1 << (bits - 1)) - (negated ? 0 : 1);
    return v <= limit;
}

// True when `e` is a numeric literal (Number or Neg(Number)); returns its
// magnitude and sign. Used for constant-range checks where inference types
// would otherwise force a widening (int) classification on the literal.
static bool unbox_int_literal(Expr* e, unsigned long long& v, bool& negated) {
    if (auto* num = dynamic_cast<Number*>(e)) {
        v = num->value; negated = false;
        return true;
    }
    if (auto* neg = dynamic_cast<Neg*>(e)) {
        if (auto* num = dynamic_cast<Number*>(neg->value.get())) {
            v = num->value; negated = true;
            return true;
        }
    }
    return false;
}

// ---------------------------------------------------------------------------
// The checker
// ---------------------------------------------------------------------------

class Checker {
public:
    explicit Checker(Program& program, const aevix::NativeSignatures& signatures)
        : program_(program), native_signatures_(signatures) {}

    bool run();
    void set_file(const std::string& f) {
        fallback_file_ = f;
        std::error_code ec;
        auto canonical = std::filesystem::canonical(f, ec);
        if (!ec) canonical_fallback_ = canonical.string();
    }
    void set_sources(std::vector<std::string> sources) { sources_ = std::move(sources); }
    void set_generic_origins(GenericOrigins origins) { generic_origins_ = std::move(origins); }
    void set_machine_output(bool enabled) { machine_output_ = enabled; }
    const DiagnosticCollector& diagnostics() const { return diags_; }

private:
    Program& program_;
    const aevix::NativeSignatures& native_signatures_;
    DiagnosticCollector diags_;
    std::string current_file_;
    std::string fallback_file_ = "input.aev";
    std::string canonical_fallback_;
    std::vector<std::string> sources_;
    GenericOrigins generic_origins_;
    const GenericDiagnosticOrigin* active_generic_ = nullptr;
    bool machine_output_ = false;

    const std::string& source_for(size_t index) const {
        if (index >= sources_.size()) return fallback_file_;
        const auto& original = sources_[index];
        // Preserve the entry path spelling already used by the caller, but
        // never apply it to a subtree originating in an imported file.
        if (original == canonical_fallback_ &&
            (!machine_output_ || std::filesystem::path(fallback_file_).is_absolute())) {
            return fallback_file_;
        }
        return original;
    }

    void emit_diagnostics() const {
        if (!machine_output_) {
            diags_.emit();
            return;
        }
        json report = json::object();
        report["diagnostics"] = json::array();
        for (const auto& d : diags_.all()) {
            const char* level = d.level == Diagnostic::Warning ? "warning" :
                                d.level == Diagnostic::Note ? "note" : "error";
            json row = {{"severity", level}, {"message", d.message}};
            if (!sources_.empty() && !d.file.empty() && d.line > 0 && d.col > 0) {
                row["source"] = d.file;
                row["line"] = d.line;
                row["column"] = d.col;
            }
            report["diagnostics"].push_back(std::move(row));
        }
        std::cerr << report.dump(-1, ' ', false, json::error_handler_t::replace) << '\n';
    }

    std::map<std::string, SemaFn> funcs_;
    std::map<std::string, SemaStruct> structs_;
    // Enum name -> variant names (program order).
    std::map<std::string, std::vector<std::string>> enums_;
    std::set<const Match*> exhaustive_matches_;
    std::map<std::string, std::map<std::string, std::string>> payload_enums_;
    std::map<const MatchExpr*, std::pair<int, bool>> match_payload_origins_;

    struct PayloadPattern {
        std::string variant;
        std::string binding;
        std::string type;
    };

    PayloadPattern check_payload_pattern(const std::string& nominal, Expr* e) {
        PayloadPattern p;
        std::string owner;
        const auto* call = dynamic_cast<const Call*>(e);
        if (call) {
            const auto dot = call->callee.rfind('.');
            if (dot != std::string::npos) {
                owner = call->callee.substr(0, dot);
                p.variant = call->callee.substr(dot + 1);
            }
        } else if (auto* member = dynamic_cast<MemberAccess*>(e)) {
            if (auto* name = dynamic_cast<Variable*>(member->object.get())) {
                owner = name->name;
                p.variant = member->member;
            }
        }
        const auto* type = aevix_builtin_sum::pattern_owner(nominal, owner) ? payload_for(nominal, p.variant) : nullptr;
        if (!type) {
            error("match pattern requires a variant of " + aevix_builtin_sum::describe(nominal), e->line, e->col);
            return {};
        }
        p.type = *type;
        if (p.type.empty() && !call) return p;
        if (!p.type.empty() && call && call->explicit_ref_args.empty() && call->args.size() == 1) {
            if (auto* binding = dynamic_cast<Variable*>(call->args[0].get())) {
                p.binding = binding->name;
                return p;
            }
        }
        error("match payload pattern requires exactly one binding for a variant with data", e->line, e->col);
        return {};
    }

    bool check_payload_coverage(const std::string& nominal, const std::set<std::string>& seen,
                                bool has_default, int line, int col) {
        if (has_default) return true;
        for (const auto& variant : enums_.at(nominal)) {
            if (!seen.count(variant)) {
                error("non-exhaustive match on " + aevix_builtin_sum::describe(nominal) + ": missing variant '" + variant + "'", line, col);
                return false;
            }
        }
        return true;
    }

    template<class Body>
    void with_payload_binding(const PayloadPattern& p, int origin, int line, int col, Body body) {
        auto original_epoch = epoch_of_;
        auto original_scope = scope_depth_of_;
        scopes_.push_back({});
        ++scope_depth_;
        if (!p.binding.empty() && p.binding != "_") {
            declare_var(p.binding, p.type, line, col);
            epoch_of_[p.binding] = origin;
        }
        body();
        --scope_depth_;
        scopes_.pop_back();
        epoch_of_ = std::move(original_epoch);
        scope_depth_of_ = std::move(original_scope);
    }

    const std::string* payload_for(const std::string& type, const std::string& variant) const {
        auto descriptor = payload_enums_.find(type);
        if (descriptor == payload_enums_.end()) return nullptr;
        auto found = descriptor->second.find(variant);
        return found == descriptor->second.end() ? nullptr : &found->second;
    }

    bool contains_payload_enum(const std::string& type, std::set<std::string>& visited) {
        const auto base = type.substr(0, type.find('['));
        if (payload_enums_.count(base)) return true;
        if (!visited.insert(base).second) return false;
        const auto structure = structs_.find(base);
        if (structure == structs_.end()) return false;
        for (const auto& field : structure->second.fields)
            if (contains_payload_enum(field.var_type, visited)) return true;
        return false;
    }

    bool contains_payload_enum(const std::string& type) {
        std::set<std::string> visited;
        return contains_payload_enum(type, visited);
    }

    // Scope stack. Top-level statements live at depth 0; every block,
    // function body, epoch, loop and if enters a new scope.
    std::vector<std::map<std::string, std::string>> scopes_;
    int epoch_depth_ = 0;
    int scope_depth_ = 0; // actual nesting level (function/block depth)
    // Variable -> epoch depth at which it was declared (-1 = no epoch).
    std::map<std::string, int> epoch_of_;
    // Variable -> scope depth at which it was declared.
    std::map<std::string, int> scope_depth_of_;

    const std::string* current_fn_ = nullptr;
    int loop_depth_ = 0; // tracks nesting inside for/while/for-in loops
    int hot_depth_ = 0;  // tracks nesting inside hot {} blocks

    static bool is_primitive(const std::string& t) {
        return t == "bool" || t == "string" || is_numeric(t);
    }

    bool is_plain_payload_record(const std::string& t) {
        const auto record = structs_.find(t);
        if (record == structs_.end()) return false;
        for (const auto& field : record->second.fields) {
            const auto& type = field.var_type;
            if (!is_primitive(type) && !(enums_.count(type) && !payload_enums_.count(type)))
                return false;
        }
        return true;
    }

    // True when the type references arena-allocated memory (slices, arrays,
    // strings, or structs containing such fields). Register-only types
    // (int, float, bool, enum) are safe to return from epochs.
    bool is_arena_linked_type(const std::string& t) {
        if (auto tagged = payload_enums_.find(t); tagged != payload_enums_.end()) {
            for (const auto& variant : tagged->second)
                if (!variant.second.empty() && is_arena_linked_type(variant.second)) return true;
            return false;
        }
        if (is_slice(t) || t == "string") return true;
        if (is_fixed_array(t)) return true;
        auto it = structs_.find(t);
        if (it != structs_.end()) {
            for (const auto& f : it->second.fields)
                if (is_arena_linked_type(f.var_type)) return true;
        }
        return false;
    }

    // True when the expression may reference arena memory.
    bool is_arena_linked_expr(Expr* e) {
        if (auto* prop = dynamic_cast<Propagate*>(e))
            return is_arena_linked_type(infer(prop));
        if (auto* c = dynamic_cast<Call*>(e)) {
            const auto period = c->callee.rfind('.');
            if (period != std::string::npos && payload_enums_.count(c->callee.substr(0, period)))
                return c->args.size() == 1 && is_arena_linked_expr(c->args[0].get());
        }
        if (auto* match = dynamic_cast<MatchExpr*>(e)) {
            if (auto found = match_payload_origins_.find(match); found != match_payload_origins_.end())
                return found->second.second;
            for (const auto& arm : match->cases)
                if (is_arena_linked_expr(arm.body.get())) return true;
            return match->default_body && is_arena_linked_expr(match->default_body.get());
        }
        if (auto* n = dynamic_cast<New*>(e)) return true;
        if (auto* al = dynamic_cast<ArrayLit*>(e)) return true;
        // A string concat allocates its result in the arena; a literal does not.
        if (auto* ad = dynamic_cast<Add*>(e)) return infer(ad) == "string";
        // A struct literal is arena-linked when any of its fields is: the
        // struct value copies the field pointers, so it carries them with it.
        if (auto* sl = dynamic_cast<StructLiteral*>(e)) {
            for (const auto& el : sl->args)
                if (is_arena_linked_expr(el.get())) return true;
            return false;
        }
        if (auto* v = dynamic_cast<Variable*>(e)) {
            std::string t = lookup_var(v->name, e->line, e->col);
            return is_arena_linked_type(t);
        }
        if (auto* c = dynamic_cast<Call*>(e)) {
            auto fn = funcs_.find(c->callee);
            if (fn != funcs_.end())
                return is_arena_linked_type(fn->second.return_type);
            return is_arena_string_builtin(c->callee);
        }
        if (auto* ma = dynamic_cast<MemberAccess*>(e))
            return is_arena_linked_type(infer(ma));
        if (auto* ix = dynamic_cast<Index*>(e))
            return is_arena_linked_type(infer(ix));
        return false;
    }

    // True for a builtin whose result is arena memory. Every string-returning
    // builtin (to_str, substr, upper, arg, ...) builds a fresh arena buffer;
    // int/bool/void builtins never do. Builtins are not declared through `func`,
    // so they are invisible to the funcs_ lookup above.
    bool is_arena_string_builtin(const std::string& name) {
        auto it = builtins().find(name);
        if (it == builtins().end()) return false;
        return is_arena_linked_type(it->second);
    }

    // Builtin explicit conversions (narrowing is only reachable through these).
    static bool is_conversion(const std::string& name) {
        return name == "to_int" || name == "to_float" || !aevix::fixed_conversion_target(name).empty();
    }

    // True when `variant` is declared by enum type `en`.
    bool is_enum_variant(const std::string& en, const std::string& variant) const;

    // True when `e` is a bare enum variant reference (e.g. `Color.red`).
    bool is_enum_variant_expr(Expr* e) const;

    // Known builtin functions and their return types.
    // These are not declared via func — they are provided by the runtime.
    static const std::map<std::string, std::string>& builtins() {
        static const std::map<std::string, std::string> m = {
            {"len",    "int"},
            {"argc",   "int"},
            {"arena_epoch_id", "i64"},
            {"arg",    "string"},
            {"time_monotonic_ns", "i64"}, {"time_sleep_ns", "int"},
            {"read",   "string"},
            {"write",  "bool"},
            {"input",  "string"},
            {"task_pair_i64", "int"},
            {"task_pool_open", "int"}, {"task_submit_i64", "int"}, {"task_cancel", "int"}, {"task_take_i64", "int"}, {"task_pool_close", "int"},
            {"file_open", "int"}, {"file_create", "int"}, {"file_next", "string"},
            {"file_status", "int"}, {"file_close", "bool"}, {"file_put", "bool"},
            {"file_stdin", "int"}, {"stdout_put", "bool"}, {"file_replace", "bool"},
            {"terminal_stdout_is_tty", "bool"}, {"terminal_stdout_size", "i64"},
            {"terminal_keys_open", "int"}, {"terminal_keys_close", "bool"}, {"terminal_keys_read", "int"},
            {"file_atomic_open", "int"}, {"file_atomic_commit", "bool"},
            {"file_contents", "string"},
            {"file_open_checked", "int"}, {"file_chunk", "string"},
            {"fifo_input_open", "int"}, {"fifo_input_wait", "int"}, {"fifo_input_status", "int"}, {"fifo_input_close", "bool"}, {"fifo_input_read", "string"},
            {"dir_open", "int"}, {"dir_next", "string"},
            {"dir_status", "int"}, {"dir_close", "bool"},
            {"stderr_line", "bool"},
            {"to_str", "string"},
            {"substr", "string"},
            {"split",  "string[]"},
            {"min",    "int"},
            {"max",    "int"},
            {"abs",    "int"},
            {"rand",   "int"},
            {"trim",   "string"},
            {"contains", "bool"},
            {"replace", "string"},
            {"upper",  "string"},
            {"lower",  "string"},
            {"startswith", "bool"},
            {"endswith", "bool"},
            {"char_at", "string"},
            {"byte_at", "int"}, {"string_from_bytes", "string"},
            {"str_hash", "int"},
            {"join",   "string"},
            {"assert", ""},
            {"exit",   ""},
            {"sqrt",   "float"},
            {"sin",    "float"},
            {"cos",    "float"},
            {"tan",    "float"},
            {"log",    "float"},
            {"exp",    "float"},
            {"floor",  "float"},
            {"ceil",   "float"},
            {"pow",    "float"},
        };
        return m;
    }

    static const std::string conversion_target(const std::string& name) {
        if (name == "to_int") return "int";
        if (name == "to_float") return "float";
        return std::string(aevix::fixed_conversion_target(name));
    }

    static bool is_slice(const std::string& t) {
        return t.size() > 2 && t.compare(t.size() - 2, 2, "[]") == 0;
    }

    static bool is_fixed_array(const std::string& t) {
        return !is_slice(t) && t.find('[') != std::string::npos;
    }

    static std::string element_type(const std::string& t) {
        size_t b = t.find('[');
        return b == std::string::npos ? t : t.substr(0, b);
    }

    // True when the compile-time constant `e` (a Number literal, possibly
    // negated or wrapped by a float conversion) fits in a slot of type `dest`.
    // On success returns true; otherwise reports a range diagnostic and returns
    // false. Non-constant expressions fall through to assignable().
    bool constant_fits(const std::string& dest, Expr* e);

    // True when `src` may be stored into a slot of type `dest`, using
    // constant-shrink for numeric literals and implicit widening otherwise.
    bool assignable(const std::string& dest, const std::string& src);

    // Assignability of an expression against a type: like assignable(), but
    // allows compile-time numeric constants to (re)fit any destination type.
    bool assignable_expr(const std::string& dest, Expr* e);

    void error(const char* msg, int line, int col);
    void error(const std::string& msg, int line, int col) { error(msg.c_str(), line, col); }
    std::string lookup_var(const std::string& name, int line, int col);
    void declare_var(const std::string& name, const std::string& type, int line, int col);

    std::string infer(Expr* e);
    std::string check_call(Call* c);
    void check_struct_lit(StructLiteral* sl);
    std::string bin_arith(Expr* l, Expr* r, int line, int col);

    // ref parameter helpers
    static bool is_lvalue(const Expr* e);
    static std::string lvalue_root(const Expr* e);

    // Epoch depth of the arena allocation a slice-typed expression refers to.
    // -1 when the expression holds no arena-referencing pointer.
    int arena_origin(Expr* e);
    int bind_depth_target(Expr* e);
    int scope_depth_target(Expr* e);
    void check_escapes_target(Expr* target, Expr* value);

    bool block_terminates(const std::vector<std::shared_ptr<Stmt>>& body) const;
    bool stmt_terminates(const Stmt& s) const;
    void check_stmt(Stmt& s);
    void check_block(const std::vector<std::shared_ptr<Stmt>>& body);
    void check_epoch(Epoch& e);
    bool check_func_placement(const std::vector<std::shared_ptr<Stmt>>& body, bool top_level);
    bool check_func_placement(const Stmt& s, bool top_level);
};

// ---------------------------------------------------------------------------

bool Checker::assignable(const std::string& dest, const std::string& src) {
    if (src.empty()) return true; // the error is reported at the source
    if (dest == src) return true;
    // Numeric widening is the only implicit arithmetic conversion; shrinking
    // is explicit (to_* builtins) or resolved at constant time (assignable_expr).
    if (is_numeric(dest) && is_numeric(src)) return numeric_convertible(src, dest);
    // A slice may be written into a slice slot when element types agree
    // (array literals are coerced contextually, see infer()).
    if (is_slice(dest) && (is_slice(src) || is_fixed_array(src)))
        return element_type(dest) == element_type(src);
    return false;
}

// True when a checkable numeric constant fits `dest`. Returns false either for
// values that overflow (already reported) or for expressions constant_fits
// cannot adjudicate (non-literals) — callers must then fall back to
// assignable(infer()). An int literal always fits a float destination.
bool Checker::constant_fits(const std::string& dest, Expr* e) {
    unsigned long long v;
    bool negated;
    if (!unbox_int_literal(e, v, negated)) return false; // not a checkable constant
    if (is_float_type(dest)) return true;                // int literal -> any float
    if (!is_int_type(dest)) return false;                // e.g. literal into a struct/enum
    if (int_const_fits(dest, v, negated)) return true;
    const std::string msg = "integer literal out of range for " + dest;
    error(msg.c_str(), e->line, e->col);
    return false;
}

// True when `src` may be stored into a slot of type `dest`, using
// constant-shrink for numeric literals and implicit widening otherwise.
bool Checker::assignable_expr(const std::string& dest, Expr* e) {
    if (!e) return true;
    unsigned long long v;
    bool negated;
    if (constant_fits(dest, e)) return true;
    // An integer literal into an int slot either fit or was already diagnosed.
    if (is_int_type(dest) && unbox_int_literal(e, v, negated)) return false;
    if (auto* fl = dynamic_cast<Float*>(e))
        return is_float_type(dest);
    if (auto* al = dynamic_cast<ArrayLit*>(e)) {
        if (is_slice(dest) || is_fixed_array(dest)) {
            // Contextual coercion: the destination fixes the element type, so
            // each element must be assignable to it (constants may shrink).
            bool ok = true;
            for (const auto& el : al->elements)
                if (!assignable_expr(element_type(dest), el.get())) {
                    error("array literal element has an incompatible type",
                          el->line, el->col);
                    ok = false;
                }
            return ok;
        }
    }
    return assignable(dest, infer(e));
}

void Checker::error(const char* msg, int line, int col) {
    if (active_generic_) {
        const auto& g = *active_generic_;
        diags_.error(std::string(msg) + " (while checking " + g.spelling +
            "; declared at " + origin_location(g.decl_path, g.decl_line, g.decl_col) +
            "; instantiated from " + origin_location(g.use_path, g.use_line, g.use_col) + ")",
            current_file_, line, col);
    } else {
        diags_.error(msg, current_file_, line, col);
    }
}

std::string Checker::lookup_var(const std::string& name, int line, int col) {
    for (size_t i = scopes_.size(); i-- > 0;) {
        auto it = scopes_[i].find(name);
        if (it != scopes_[i].end()) return it->second;
    }
    error("undefined variable", line, col);
    return "";
}

void Checker::declare_var(const std::string& name, const std::string& type, int line, int col) {
    auto& top = scopes_.back();
    if (top.count(name)) {
        error("redeclaration of variable", line, col);
        return;
    }
    top[name] = type;
    epoch_of_[name] = epoch_depth_;
    scope_depth_of_[name] = scope_depth_;
}

bool Checker::is_enum_variant(const std::string& en, const std::string& variant) const {
    auto it = enums_.find(en);
    if (it == enums_.end()) return false;
    for (const auto& v : it->second)
        if (v == variant) return true;
    return false;
}

bool Checker::is_enum_variant_expr(Expr* e) const {
    auto* ma = dynamic_cast<MemberAccess*>(e);
    if (!ma) return false;
    auto* v = dynamic_cast<Variable*>(ma->object.get());
    if (!v || !enums_.count(v->name)) return false;
    return is_enum_variant(v->name, ma->member);
}

// ---------------------------------------------------------------------------
// Type inference
// ---------------------------------------------------------------------------

std::string Checker::infer(Expr* e) {
    if (auto* n = dynamic_cast<Number*>(e)) { (void)n; return "int"; }
    if (auto* f = dynamic_cast<Float*>(e)) { (void)f; return "float"; }
    if (auto* b = dynamic_cast<Bool*>(e)) { (void)b; return "bool"; }
    if (auto* s = dynamic_cast<String*>(e)) { (void)s; return "string"; }
    if (auto* v = dynamic_cast<Variable*>(e)) {
        return lookup_var(v->name, e->line, e->col);
    }
    if (auto* n = dynamic_cast<Neg*>(e)) {
        // A bare literal over i32 max only fits when the negation targets a
        // widened slot, which assignable_expr/constant_fits decide downstream.
        if (auto* lit = dynamic_cast<Number*>(n->value.get()))
            if (lit->value > 0x80000000ULL)
                error("integer literal out of range for int (annotate a wider type)",
                      e->line, e->col);
        std::string t = infer(n->value.get());
        if (!is_signed_int(t) && !is_float_type(t))
            error("negation requires a signed number", e->line, e->col);
        return t;
    }
    if (auto* un = dynamic_cast<Not*>(e)) {
        if (infer(un->value.get()) != "bool") error("! requires a bool", e->line, e->col);
        return "bool";
    }
    if (auto* a = dynamic_cast<Add*>(e))
        return bin_arith(a->left.get(), a->right.get(), e->line, e->col);
    if (auto* sub = dynamic_cast<Sub*>(e))
        return bin_arith(sub->left.get(), sub->right.get(), e->line, e->col);
    if (auto* m = dynamic_cast<Mul*>(e))
        return bin_arith(m->left.get(), m->right.get(), e->line, e->col);
    if (auto* d = dynamic_cast<Div*>(e))
        return bin_arith(d->left.get(), d->right.get(), e->line, e->col);
    if (auto* m = dynamic_cast<Mod*>(e))
        return bin_arith(m->left.get(), m->right.get(), e->line, e->col);
    if (auto* c = dynamic_cast<CmpOp*>(e)) {
        std::string t1 = infer(c->left.get()), t2 = infer(c->right.get());
        if (contains_payload_enum(t1) || contains_payload_enum(t2)) {
            error("compare enum payloads through match", e->line, e->col);
            return "bool";
        }
        if (!t1.empty() && !t2.empty()) {
            const bool relational = c->op == "<" || c->op == ">" ||
                                    c->op == "<=" || c->op == ">=";
            bool num_ok = false;
            if (is_numeric(t1) && is_numeric(t2)) {
                // Constants may shrink against the typed side's range.
                unsigned long long v; bool neg;
                num_ok = (unbox_int_literal(c->left.get(), v, neg)
                              ? (is_float_type(t2) || int_const_fits(t2, v, neg))
                              : true)
                      && (unbox_int_literal(c->right.get(), v, neg)
                              ? (is_float_type(t1) || int_const_fits(t1, v, neg))
                              : true)
                      && (!is_int_type(t1) || !is_int_type(t2) ||
                          common_numeric(t1, t2) != "" ||
                          unbox_int_literal(c->left.get(), v, neg) ||
                          unbox_int_literal(c->right.get(), v, neg));
            }
            if (relational) {
                if (!num_ok)
                    error("comparison requires numbers of compatible type", e->line, e->col);
            } else if (t1 != t2 && !num_ok) {
                error("== and != require operands of the same type", e->line, e->col);
            }
        }
        return "bool";
    }
    if (auto* an = dynamic_cast<And*>(e)) {
        if (infer(an->left.get()) != "bool" || infer(an->right.get()) != "bool")
            error("&& requires bools", e->line, e->col);
        return "bool";
    }
    if (auto* orr = dynamic_cast<Or*>(e)) {
        if (infer(orr->left.get()) != "bool" || infer(orr->right.get()) != "bool")
            error("|| requires bools", e->line, e->col);
        return "bool";
    }
    if (auto* prop = dynamic_cast<Propagate*>(e)) {
        const auto operand = infer(prop->operand.get());
        const auto* ok = payload_for(operand, "Ok");
        const auto* err = payload_for(operand, "Err");
        if (!aevix_builtin_sum::is_kind(operand, "Result") || !ok || !err) {
            error("'?' requires a Result value", e->line, e->col);
            return "";
        }
        const auto returned = current_fn_ ? funcs_.at(*current_fn_).return_type : "";
        const auto* out_err = payload_for(returned, "Err");
        if (!aevix_builtin_sum::is_kind(returned, "Result") || !out_err)
            error("'?' requires an enclosing function returning Result", e->line, e->col);
        else if (*out_err != *err)
            error("'?' must propagate exactly the enclosing function's error type", e->line, e->col);
        else if (is_arena_linked_type(*err) && arena_origin(prop->operand.get()) > 0)
            error("'?' cannot return an error that may reference epoch storage", e->line, e->col);
        return *ok;
    }
    if (auto* mx = dynamic_cast<MatchExpr*>(e)) {
        std::string scrut = infer(mx->scrutinee.get());
        if (payload_enums_.count(scrut)) {
            const int origin = arena_origin(mx->scrutinee.get());
            std::pair<int, bool> result_provenance{-1, false};
            std::set<std::string> seen;
            std::string result;
            auto check_value = [&](Expr* body) {
                const auto type = infer(body);
                if (result.empty()) result = type;
                else if (!type.empty() && type != result)
                    error("match expression branches have different types", body->line, body->col);
                if (!type.empty()) {
                    result_provenance.first = std::max(result_provenance.first, arena_origin(body));
                    result_provenance.second |= is_arena_linked_expr(body);
                }
            };
            for (auto& arm : mx->cases) {
                auto p = check_payload_pattern(scrut, arm.value.get());
                if (p.variant.empty()) continue;
                if (!seen.insert(p.variant).second)
                    error("duplicate case '" + p.variant + "' in match", arm.value->line, arm.value->col);
                with_payload_binding(p, origin, arm.value->line, arm.value->col,
                                     [&] { check_value(arm.body.get()); });
            }
            if (mx->default_body) check_value(mx->default_body.get());
            check_payload_coverage(scrut, seen, static_cast<bool>(mx->default_body), e->line, e->col);
            match_payload_origins_[mx] = result_provenance;
            return result;
        }
        bool is_enum = !scrut.empty() && enums_.count(scrut) > 0;
        std::vector<std::string> covered;
        std::string result;
        auto check_arm = [&](Expr* body) {
            std::string bt = infer(body);
            if (result.empty()) result = bt;
            else if (!bt.empty() && bt != result)
                error("match expression branches have different types", body->line, body->col);
        };
        for (auto& c : mx->cases) {
            std::string vt = infer(c.value.get());
            if (!vt.empty() && !scrut.empty() && vt != scrut)
                error("match case type mismatch", c.value->line, c.value->col);
            if (is_enum) {
                if (auto* ma = dynamic_cast<MemberAccess*>(c.value.get())) {
                    if (auto* v = dynamic_cast<Variable*>(ma->object.get()))
                        if (v->name == scrut)
                            covered.push_back(ma->member);
                }
            }
            check_arm(c.body.get());
        }
        if (mx->default_body) check_arm(mx->default_body.get());
        if (is_enum) {
            auto it = enums_.find(scrut);
            if (mx->default_body == nullptr && it != enums_.end()) {
                for (const auto& v : it->second) {
                    if (std::find(covered.begin(), covered.end(), v) == covered.end()) {
                        error("non-exhaustive match on " + scrut + ": missing variant '" + v + "'", e->line, e->col);
                        break;
                    }
                }
            }
            std::set<std::string> seen;
            for (const auto& v : covered) {
                if (seen.count(v)) {
                    error("duplicate case '" + v + "' in match", e->line, e->col);
                    break;
                }
                seen.insert(v);
            }
        } else if (mx->default_body == nullptr) {
            error("match expression requires a default branch", e->line, e->col);
        }
        return result;
    }
    if (auto* ix = dynamic_cast<Index*>(e)) {
        std::string obj = infer(ix->object.get());
        std::string idx = infer(ix->index.get());
        // Strings are i8 slices and support indexing.
        bool indexable = is_slice(obj) || is_fixed_array(obj) || obj == "string";
        if (obj.empty() || !indexable)
            error("indexing a non-array value", e->line, e->col);
        if (!is_int_type(idx)) error("array index must be an integer", e->line, e->col);
        return obj == "string" ? "int" : element_type(obj);
    }
    if (auto* ma = dynamic_cast<MemberAccess*>(e)) {
        // Enum variant: the object is the enum *type* name (`Color.red`),
        // not a variable. Detect it before the object-inference path.
        if (auto* tv = dynamic_cast<Variable*>(ma->object.get())) {
            auto eit = enums_.find(tv->name);
            if (eit != enums_.end()) {
                if (!is_enum_variant(tv->name, ma->member)) {
                    error("unknown enum variant", e->line, e->col);
                    return "";
                }
                if (const auto* payload = payload_for(tv->name, ma->member);
                    payload && !payload->empty()) {
                    error("enum variant requires its payload", e->line, e->col);
                }
                return tv->name;
            }
        }
        std::string obj = infer(ma->object.get());
        auto it = structs_.find(obj);
        if (it == structs_.end()) {
            error("member access on a non-struct value", e->line, e->col);
            return "";
        }
        for (const StructField& f : it->second.fields)
            if (f.name == ma->member) return f.var_type;
        error("unknown member", e->line, e->col);
        return "";
    }
    if (auto* sl = dynamic_cast<StructLiteral*>(e)) {
        check_struct_lit(sl);
        return sl->name;
    }
    if (auto* n = dynamic_cast<New*>(e)) {
        if (!is_int_type(infer(n->size.get())))
            error("array size must be an integer", e->line, e->col);
        if (!is_primitive(n->base) && !structs_.count(n->base) && !enums_.count(n->base))
            error("new of unknown element type", e->line, e->col);
        return n->base + "[]";
    }
    if (auto* al = dynamic_cast<ArrayLit*>(e)) {
        std::string elem;
        for (const auto& el : al->elements) {
            std::string t = infer(el.get());
            if (elem.empty()) elem = t;
            else if (t != elem && !assignable(elem, t) && !assignable(t, elem)) {
                error("array literal has mixed element types", e->line, e->col);
                break;
            }
        }
        return elem + "[]";
    }
    if (auto* c = dynamic_cast<Call*>(e)) {
        auto result = check_call(c);
        if (result.empty() && native_signatures_.count(c->callee)) {
            error("void native function '" + c->callee + "' cannot be used as a value",
                  c->line, c->col);
        }
        return result;
    }
    error("could not determine expression type", e->line, e->col);
    return "";
}

std::string Checker::bin_arith(Expr* l, Expr* r, int line, int col) {
    std::string lt = infer(l), rt = infer(r);
    if (lt.empty() || rt.empty()) return "";
    std::string res = common_numeric(lt, rt);
    if (res.empty()) {
        error("binary operator requires two numbers of compatible type", line, col);
        return "";
    }
    return res;
}

// ---------------------------------------------------------------------------
// Escape analysis (memory model: a slice must not outlive its epoch)
// ---------------------------------------------------------------------------

int Checker::arena_origin(Expr* e) {
    if (auto* prop = dynamic_cast<Propagate*>(e)) {
        if (!is_arena_linked_type(infer(prop))) return -1;
        return arena_origin(prop->operand.get());
    }
    if (auto* c = dynamic_cast<Call*>(e)) {
        const auto period = c->callee.rfind('.');
        if (period != std::string::npos && payload_enums_.count(c->callee.substr(0, period)))
            return c->args.size() == 1 ? arena_origin(c->args[0].get()) : -1;
    }
    // A match yields one arm's value, not its selector or patterns.
    if (auto* match = dynamic_cast<MatchExpr*>(e)) {
        if (auto found = match_payload_origins_.find(match); found != match_payload_origins_.end())
            return found->second.first;
        int depth = -1;
        for (const auto& arm : match->cases)
            depth = std::max(depth, arena_origin(arm.body.get()));
        if (match->default_body)
            depth = std::max(depth, arena_origin(match->default_body.get()));
        return depth;
    }
    if (auto* n = dynamic_cast<New*>(e))
        return epoch_depth_ > 0 ? epoch_depth_ : -1;
    if (auto* ad = dynamic_cast<Add*>(e)) {
        // A string concat builds a fresh arena buffer. A literal operand is
        // a module-level constant, but the concatenation itself is not.
        if (infer(ad) != "string") return -1;
        return epoch_depth_ > 0 ? epoch_depth_ : -1;
    }
    if (auto* al = dynamic_cast<ArrayLit*>(e)) {
        int m = epoch_depth_ > 0 ? epoch_depth_ : -1;
        for (const auto& el : al->elements)
            m = std::max(m, arena_origin(el.get()));
        return m;
    }
    // A struct literal allocates no arena memory itself, but its fields may
    // already point into the arena — the value is only as safe as its
    // arena-linked fields, so track their origin rather than the literal's.
    if (auto* sl = dynamic_cast<StructLiteral*>(e)) {
        int m = -1;
        for (const auto& el : sl->args)
            m = std::max(m, arena_origin(el.get()));
        return m;
    }
    // The origin question is "may this value reference arena memory, and at
    // which depth did that memory get bound". It must use the struct-aware
    // predicate: a slice wrapped in a struct field is still arena memory and
    // would otherwise slip through as a plain composite value.
    if (auto* v = dynamic_cast<Variable*>(e)) {
        std::string t = lookup_var(v->name, e->line, e->col);
        if (!is_arena_linked_type(t)) return -1;
        auto it = epoch_of_.find(v->name);
        return it != epoch_of_.end() ? it->second : -1;
    }
    if (auto* ma = dynamic_cast<MemberAccess*>(e)) {
        if (!is_arena_linked_type(infer(ma))) return -1;
        return arena_origin(ma->object.get());
    }
    if (auto* ix = dynamic_cast<Index*>(e)) {
        if (!is_arena_linked_type(infer(ix))) return -1;
        return arena_origin(ix->object.get());
    }
    // A callee may allocate in the epoch we are currently in; assume it does
    // so that a returned value cannot be bound to an outer scope. Builtins are
    // not in funcs_, but the string-returning ones allocate all the same.
    if (auto* c = dynamic_cast<Call*>(e)) {
        auto it = funcs_.find(c->callee);
        if (it != funcs_.end()) {
            if (!is_arena_linked_type(it->second.return_type)) return -1;
        } else if (!is_arena_string_builtin(c->callee)) {
            return -1;
        }
        return epoch_depth_ > 0 ? epoch_depth_ : -1;
    }
    return -1;
}

int Checker::bind_depth_target(Expr* e) {
    if (auto* v = dynamic_cast<Variable*>(e)) {
        auto it = epoch_of_.find(v->name);
        return it != epoch_of_.end() ? it->second : -1;
    }
    if (auto* ix = dynamic_cast<Index*>(e))
        return bind_depth_target(ix->object.get());
    if (auto* ma = dynamic_cast<MemberAccess*>(e))
        return bind_depth_target(ma->object.get());
    return -1;
}

int Checker::scope_depth_target(Expr* e) {
    if (auto* v = dynamic_cast<Variable*>(e)) {
        auto it = scope_depth_of_.find(v->name);
        return it != scope_depth_of_.end() ? it->second : -1;
    }
    if (auto* ix = dynamic_cast<Index*>(e))
        return scope_depth_target(ix->object.get());
    if (auto* ma = dynamic_cast<MemberAccess*>(e))
        return scope_depth_target(ma->object.get());
    return -1;
}

void Checker::check_escapes_target(Expr* target, Expr* value) {
    int origin = arena_origin(value);
    if (origin <= 0) return; // primitives are copied; file-scope values are safe
    int target_depth = bind_depth_target(target);
    if (target_depth < origin) {
        error("value assigned outside its epoch may be freed while referenced",
              value->line, value->col);
    }
}

// ---------------------------------------------------------------------------
// ref parameter helpers
// ---------------------------------------------------------------------------

// A ref binds existing storage rather than converting a value. Only the two
// spelling aliases share a storage type; retain nominal types and array shape.
static std::string canonical_ref_type(const std::string& type) {
    const auto bracket = type.find('[');
    const auto base = type.substr(0, bracket);
    const auto canonical = base == "int" ? "i32" : base == "float" ? "f64" : base;
    return bracket == std::string::npos ? canonical : canonical + type.substr(bracket);
}

bool Checker::is_lvalue(const Expr* e) {
    return dynamic_cast<const Variable*>(e) || dynamic_cast<const Index*>(e)
        || dynamic_cast<const MemberAccess*>(e);
}

std::string Checker::lvalue_root(const Expr* e) {
    if (auto* v = dynamic_cast<const Variable*>(e)) return v->name;
    if (auto* ix = dynamic_cast<const Index*>(e)) return lvalue_root(ix->object.get());
    if (auto* ma = dynamic_cast<const MemberAccess*>(e)) return lvalue_root(ma->object.get());
    return "";
}

// ---------------------------------------------------------------------------
// Statement walking
// ---------------------------------------------------------------------------

void Checker::check_struct_lit(StructLiteral* sl) {
    auto it = structs_.find(sl->name);
    if (it == structs_.end()) {
        error("unknown struct type", sl->line, sl->col);
        return;
    }
    const SemaStruct& st = it->second;
    const size_t nargs = sl->args.size();
    size_t named = 0;
    for (const auto& fn : sl->field_names)
        if (!fn.empty()) ++named;

    // Named fields may appear in any order; positional ones must follow the
    // declaration. Mixing the two styles is rejected so a reader never has to
    // guess which slot a given argument lands in.
    if (named > 0 && named != sl->field_names.size()) {
        error("cannot mix named and positional struct fields", sl->line, sl->col);
        return;
    }

    // Field index -> argument index.
    std::vector<size_t> order(st.fields.size(), sl->args.size());
    if (named == 0) {
        if (st.fields.size() != nargs) {
            error("wrong number of arguments for struct literal", sl->line, sl->col);
            return;
        }
        for (size_t i = 0; i < nargs; ++i) order[i] = i;
    } else {
        std::vector<bool> seen(st.fields.size(), false);
        for (size_t i = 0; i < nargs; ++i) {
            const std::string& fname = sl->field_names[i];
            size_t j = 0;
            for (; j < st.fields.size(); ++j)
                if (st.fields[j].name == fname) break;
            if (j == st.fields.size()) {
                error("struct '" + sl->name + "' has no field '" + fname + "'", sl->line, sl->col);
                return;
            }
            if (seen[j]) {
                error("duplicate field '" + fname + "' in struct literal", sl->line, sl->col);
                return;
            }
            seen[j] = true;
            order[j] = i;
        }
        for (size_t j = 0; j < st.fields.size(); ++j) {
            if (!seen[j]) {
                error("missing field '" + st.fields[j].name + "' in struct literal", sl->line, sl->col);
                return;
            }
        }
    }

    for (size_t j = 0; j < st.fields.size(); ++j) {
        if (!assignable_expr(st.fields[j].var_type, sl->args[order[j]].get()))
            error("struct literal field type mismatch", sl->line, sl->col);
    }
}

std::string Checker::check_call(Call* c) {
    const auto period = c->callee.rfind('.');
    if (period != std::string::npos) {
        const auto type = c->callee.substr(0, period);
        if (payload_enums_.count(type)) {
            const auto* payload = payload_for(type, c->callee.substr(period + 1));
            if (!payload || payload->empty() || c->args.size() != 1 || !c->explicit_ref_args.empty())
                error("enum constructor requires one by-value payload", c->line, c->col);
            else if (!assignable_expr(*payload, c->args[0].get()))
                error("enum constructor payload type mismatch", c->line, c->col);
            return type;
        }
    }
    if (auto signature=aevix_task_policy::pool_args(c->callee); !signature.empty()) {
        using A = aevix_task_policy::PoolArg;
        std::vector<size_t> refs;
        for (size_t i=0;i<signature.size();++i)
            if (signature[i]==A::word_ref) refs.push_back(i);
        if(c->args.size()!=signature.size() || c->explicit_ref_args!=refs) {
            error(c->callee + " has invalid argument or explicit ref positions", c->line, c->col);
            return "int";
        }
        for (size_t i=0;i<signature.size();++i) {
            const auto* arg=c->args[i].get();
            const auto* name=dynamic_cast<const Variable*>(arg);
            if (signature[i]==A::worker) {
                const FuncDecl* worker=nullptr;
                if(name) for(const auto& stmt:program_.body)
                    if(stmt->kind==Stmt::Kind::FuncDecl && stmt->func_decl->name==name->name)
                        worker=stmt->func_decl.get();
                if(!worker || !aevix_task_policy::admits(*worker))
                    error(c->callee+" worker must be an eligible local scalar i64(i64) function",arg->line,arg->col);
            } else {
                const auto type=infer(c->args[i].get());
                if(signature[i]==A::int_value ? (type!="int" && type!="i32") :
                    (type!="i64" || (signature[i]==A::word_ref && !name)))
                    error(c->callee+" argument storage does not match the scalar task signature",arg->line,arg->col);
            }
        }
        return "int";
    }
    if (c->callee == "task_pair_i64") {
        if (c->args.size() != 5 || c->explicit_ref_args != std::vector<std::size_t>{3, 4}) {
            error("task_pair_i64 expects worker, two i64 inputs and two explicit ref outputs", c->line, c->col);
            return "int";
        }
        const auto* name = dynamic_cast<const Variable*>(c->args[0].get());
        const FuncDecl* worker = nullptr;
        if (name) for (const auto& stmt : program_.body) {
            if (stmt->kind == Stmt::Kind::FuncDecl && stmt->func_decl->name == name->name)
                worker = stmt->func_decl.get();
        }
        if (!worker || !aevix_task_policy::admits(*worker))
            error("task_pair_i64 worker must be an eligible local scalar i64(i64) function",
                  c->args[0]->line, c->args[0]->col);
        for (size_t i = 1; i < 5; ++i) {
            const auto* arg = c->args[i].get();
            if ((i >= 3 && !dynamic_cast<const Variable*>(arg)) || infer(c->args[i].get()) != "i64")
                error("task_pair_i64 inputs and ref output storage must be i64", arg->line, arg->col);
        }
        return "int";
    }
    if (!c->explicit_ref_args.empty()) {
        auto declared = funcs_.find(c->callee);
        const bool aevix_function = declared != funcs_.end() &&
            !native_signatures_.count(c->callee) && !is_conversion(c->callee) &&
            !builtins().count(c->callee);
        for (const auto index : c->explicit_ref_args) {
            if (!aevix_function || index >= declared->second.params.size() ||
                !declared->second.params[index].is_ref) {
                const auto* arg = c->args[index].get();
                error("explicit ref argument requires a declared ref parameter", arg->line, arg->col);
            }
        }
    }
    if (auto native = native_signatures_.find(c->callee); native != native_signatures_.end()) {
        const auto& signature = native->second;
        if (signature.params.size() != c->args.size()) {
            error("wrong number of arguments for native function '" + c->callee + "'",
                  c->line, c->col);
            return signature.result;
        }
        for (size_t i = 0; i < signature.params.size(); ++i) {
            auto* argument = c->args[i].get();
            const auto& expected = signature.params[i];
            const std::string actual = infer(argument);
            if (aevix::canonical_native_scalar(actual) != expected) {
                error("native function '" + c->callee + "' argument " + std::to_string(i + 1) +
                      " must be " + expected + " (use an explicit conversion)",
                      argument->line, argument->col);
            } else {
                constant_fits(expected, argument);
            }
        }
        return signature.result;
    }
    // Explicit conversions are builtins: any numeric may be converted, and a
    // constant argument is range-checked against the target type.
    if (is_conversion(c->callee)) {
        if (c->args.size() != 1)
            error("conversion function expects one argument", c->line, c->col);
        else {
            std::string t = infer(c->args[0].get());
            bool is_parse = (c->callee == "to_int" || c->callee == "to_float");
            if (is_parse) {
                if (t != "string" && !is_numeric(t))
                    error("conversion requires a numeric or string argument", c->line, c->col);
                if (t != "string")
                    constant_fits(conversion_target(c->callee), c->args[0].get());
            } else {
                if ((c->callee == "to_u8" || c->callee == "to_i64") && !is_int_type(t))
                    error("conversion requires an integer argument", c->line, c->col);
                else if (!is_numeric(t))
                    error("conversion requires a numeric argument", c->line, c->col);
                else
                    constant_fits(conversion_target(c->callee), c->args[0].get());
            }
        }
        return conversion_target(c->callee);
    }
    // Known runtime builtins — accept without declaration.
    auto bi = builtins().find(c->callee);
    if (bi != builtins().end()) {
        // Validate argument counts and types for builtins.
        const std::string& name = c->callee;
        if (name == "time_monotonic_ns" || name == "time_sleep_ns") {
            if (name == "time_monotonic_ns") {
                if (!c->args.empty()) error(name + "() expects no arguments", c->line, c->col);
            } else if (c->args.size() != 1) {
                error(name + "() expects one argument", c->line, c->col);
            } else if (infer(c->args[0].get()) != "i64") {
                error(name + "() duration must be i64", c->line, c->col);
            }
            return bi->second;
        }
        if (name == "terminal_keys_open" || name == "terminal_keys_close" || name == "terminal_keys_read") {
            const size_t count = name == "terminal_keys_open" ? 0 : (name == "terminal_keys_close" ? 1 : 2);
            if (c->args.size() != count) {
                error(name + "() expects " + std::to_string(count) + " argument(s)", c->line, c->col);
                return bi->second;
            }
            for (size_t i = 0; i < count; ++i) {
                auto ty = infer(c->args[i].get());
                if (ty != "int" && ty != "i32")
                    error(name + "() requires int arguments", c->line, c->col);
            }
            return bi->second;
        }
        if (name == "string_from_bytes") {
            if (c->args.size() != 2) {
                error("string_from_bytes() expects two arguments", c->line, c->col);
            } else {
                auto bytes = infer(c->args[0].get());
                if (bytes != "u8[]")
                    error("string_from_bytes() first argument must be u8[]", c->line, c->col);
                auto count = infer(c->args[1].get());
                if (count != "int" && count != "i32")
                    error("string_from_bytes() second argument must be int", c->line, c->col);
            }
            return bi->second;
        }
        if (name == "file_open" || name == "file_create" || name == "file_next" ||
            name == "file_status" || name == "file_close" || name == "file_put" ||
            name == "stderr_line" || name == "stdout_put" || name == "file_replace" ||
            name == "file_contents" || name == "file_atomic_open" ||
            name == "file_atomic_commit" || name == "file_open_checked" ||
            name == "file_chunk" || name == "dir_open" || name == "dir_next" ||
            name == "dir_status" || name == "dir_close" ||
            name == "fifo_input_open" || name == "fifo_input_wait" || name == "fifo_input_status" || name == "fifo_input_close" || name == "fifo_input_read") {
            bool first_string = name == "file_open" || name == "file_create" ||
                                name == "stderr_line" || name == "stdout_put" ||
                                name == "file_replace" || name == "file_atomic_open" ||
                                name == "file_open_checked" || name == "dir_open" || name == "fifo_input_open";
            bool two_args = name == "file_next" || name == "file_put" ||
                            name == "file_replace" || name == "file_contents" ||
                            name == "file_chunk" || name == "dir_open" || name == "fifo_input_wait" || name == "fifo_input_read";
            if (c->args.size() != (two_args ? 2 : 1)) {
                error(name + "() expects " + (two_args ? "two arguments" : "one argument"), c->line, c->col);
                return bi->second;
            }
            auto check_arg = [&](size_t i, bool string_arg) {
                auto ty = infer(c->args[i].get());
                if (string_arg ? ty != "string" : (ty != "int" && ty != "i32"))
                    error(name + "() argument " + std::to_string(i + 1) +
                          (string_arg ? " must be a string" : " must be int"), c->line, c->col);
            };
            check_arg(0, first_string);
            if (two_args) check_arg(1, name == "file_put" || name == "file_replace");
            return bi->second;
        }
        if (name == "len" && c->args.size() != 1)
            error("len() expects one argument", c->line, c->col);
        else if ((name == "argc" || name == "input" || name == "file_stdin" ||
                  name == "arena_epoch_id" || name == "terminal_stdout_is_tty" ||
                  name == "terminal_stdout_size") && c->args.size() != 0)
            error(name + "() expects no arguments", c->line, c->col);
        else if (name == "arg" && c->args.size() != 1)
            error("arg() expects one argument", c->line, c->col);
        else if (name == "exit" && c->args.size() != 1)
            error("exit() expects one argument", c->line, c->col);
        else if (name == "assert" && c->args.size() != 1)
            error("assert() expects one argument", c->line, c->col);
        else if (name == "rand" && c->args.size() != 1)
            error("rand() expects one argument", c->line, c->col);
        else if (name == "abs" && c->args.size() != 1)
            error("abs() expects one argument", c->line, c->col);
        else if (name == "trim" && c->args.size() != 1)
            error("trim() expects one argument", c->line, c->col);
        else if (name == "upper" && c->args.size() != 1)
            error("upper() expects one argument", c->line, c->col);
        else if (name == "lower" && c->args.size() != 1)
            error("lower() expects one argument", c->line, c->col);
        else if (name == "char_at" && c->args.size() != 2)
            error("char_at() expects two arguments", c->line, c->col);
        else if (name == "byte_at") {
            if (c->args.size() != 2) {
                error("byte_at() expects two arguments", c->line, c->col);
            } else {
                if (infer(c->args[0].get()) != "string")
                    error("byte_at() first argument must be a string", c->line, c->col);
                std::string index = infer(c->args[1].get());
                if (index != "int" && index != "i32")
                    error("byte_at() second argument must be an int", c->line, c->col);
                else
                    constant_fits("int", c->args[1].get());
            }
        }
        else if (name == "str_hash" && c->args.size() != 1)
            error("str_hash() expects one argument", c->line, c->col);
        else if ((name == "min" || name == "max") && c->args.size() != 2)
            error(name + "() expects two arguments", c->line, c->col);
        else if (name == "write" && c->args.size() != 2)
            error("write() expects two arguments", c->line, c->col);
        else if (name == "read" && c->args.size() != 1)
            error("read() expects one argument", c->line, c->col);
        else if (name == "to_str" && c->args.size() != 1)
            error("to_str() expects one argument", c->line, c->col);
        else if (name == "substr" && c->args.size() != 3)
            error("substr() expects three arguments", c->line, c->col);
        else if (name == "split" && c->args.size() != 2)
            error("split() expects two arguments", c->line, c->col);
        else if (name == "join" && c->args.size() != 2)
            error("join() expects two arguments", c->line, c->col);
        else if (name == "contains" && c->args.size() != 2)
            error("contains() expects two arguments", c->line, c->col);
        else if (name == "replace" && c->args.size() != 3)
            error("replace() expects three arguments", c->line, c->col);
        else if (name == "startswith" && c->args.size() != 2)
            error("startswith() expects two arguments", c->line, c->col);
        else if (name == "endswith" && c->args.size() != 2)
            error("endswith() expects two arguments", c->line, c->col);
        // Type checks for specific builtins.
        if (c->args.size() >= 1) {
            if ((name == "rand" || name == "exit") && !is_int_type(infer(c->args[0].get())))
                error(name + "() expects an integer argument", c->line, c->col);
            if (name == "assert" && !(is_int_type(infer(c->args[0].get())) || infer(c->args[0].get()) == "bool"))
                error("assert() expects an integer or boolean argument", c->line, c->col);
            if ((name == "trim" || name == "upper" || name == "lower" || name == "read" || name == "str_hash") && infer(c->args[0].get()) != "string")
                error(name + "() expects a string argument", c->line, c->col);
            if (name == "len" && !is_slice(infer(c->args[0].get())) && !is_fixed_array(infer(c->args[0].get())) && infer(c->args[0].get()) != "string")
                error("len() expects an array or string", c->line, c->col);
        }
        if (c->args.size() >= 2) {
            if ((name == "write" || name == "split" || name == "contains"
                 || name == "startswith" || name == "endswith" || name == "replace")
                && infer(c->args[0].get()) != "string")
                error(name + "() first argument must be a string", c->line, c->col);
            if (name == "join" && !is_slice(infer(c->args[0].get()))
                && !is_fixed_array(infer(c->args[0].get())))
                error("join() first argument must be a string array", c->line, c->col);
            if (name == "join" && infer(c->args[1].get()) != "string")
                error("join() second argument must be a string", c->line, c->col);
            if ((name == "min" || name == "max") && (!is_numeric(infer(c->args[0].get())) || !is_numeric(infer(c->args[1].get()))))
                error(name + "() expects numeric arguments", c->line, c->col);
        }
        return bi->second;
    }
    auto it = funcs_.find(c->callee);
    if (it == funcs_.end()) {
        error("call to undefined function", c->line, c->col);
        return "";
    }
    const SemaFn& fn = it->second;
    const auto origin_it = generic_origins_.find(c->callee);
    const auto origin = origin_it == generic_origins_.end() ? nullptr : &origin_it->second;
    auto call_error = [&](std::string message, int line, int col) {
        if (origin && origin != active_generic_)
            message += " (" + origin->spelling + "; generic declared at " +
                origin_location(origin->decl_path, origin->decl_line, origin->decl_col) + ")";
        error(message, line, col);
    };
    if (fn.params.size() != c->args.size()) {
        call_error("wrong number of arguments in function call", c->line, c->col);
        return fn.return_type;
    }
    for (size_t i = 0; i < fn.params.size(); ++i) {
        const Param& p = fn.params[i];
        Expr* arg = c->args[i].get();
        if (p.is_ref) {
            if (!is_lvalue(arg) || lvalue_root(arg).empty()) {
                call_error("ref parameter requires an lvalue argument", c->line, c->col);
                continue;
            }
            if (is_enum_variant_expr(arg)) {
                call_error("ref parameter cannot bind an enum variant", c->line, c->col);
                continue;
            }
            if (auto* index = dynamic_cast<Index*>(arg)) {
                const auto indexed_type = infer(index->object.get());
                if (indexed_type == "string") {
                    call_error("ref parameter cannot bind an indexed string byte", arg->line, arg->col);
                    continue;
                }
            }
            const auto actual = infer(arg);
            if (!actual.empty() && canonical_ref_type(actual) != canonical_ref_type(p.var_type)) {
                call_error("ref argument requires exact storage type '" + p.var_type +
                      "'; got '" + actual + "'", arg->line, arg->col);
            }
        } else if (!assignable_expr(p.var_type, arg)) {
            std::string message = "argument type mismatch in function call";
            if (origin)
                message += ": argument " + std::to_string(i + 1) + " expects '" + p.var_type + "'";
            call_error(message, origin ? arg->line : c->line, origin ? arg->col : c->col);
        }
    }
    // Two ref parameters of one call must not alias the same variable:
    // the callee could otherwise write to one via the other.
    std::set<std::string> seen;
    for (size_t i = 0; i < fn.params.size(); ++i) {
        const Param& p = fn.params[i];
        if (!p.is_ref) continue;
        std::string root = lvalue_root(c->args[i].get());
        if (root.empty()) continue;
        if (!seen.insert(root).second)
            error("two ref parameters bound to the same variable", c->line, c->col);
    }
    // Param escape check: if an arena-linked argument is passed to a parameter
    // that escapes, the value would dangle after the calling scope ends.
    // For ref params the same risk applies: the callee can store the address,
    // so we must also reject arena-linked ref arguments when the callee escapes
    // them.
    for (size_t i = 0; i < fn.params.size(); ++i) {
        if (fn.escaping_params.count((int)i) && is_arena_linked_expr(c->args[i].get())) {
            int origin = arena_origin(c->args[i].get());
            if (origin > 0) {
                error("passing epoch-allocated value to function may cause escape",
                      c->line, c->col);
            }
        }
    }
    return fn.return_type;
}

void Checker::check_epoch(Epoch& e) {
    epoch_depth_++;
    scope_depth_++;
    scopes_.push_back({});
    for (auto& s : e.body) check_stmt(*s);
    scopes_.pop_back();
    scope_depth_--;
    epoch_depth_--;
}

void Checker::check_block(const std::vector<std::shared_ptr<Stmt>>& body) {
    scope_depth_++;
    scopes_.push_back({});
    for (auto& s : body) check_stmt(*s);
    scopes_.pop_back();
    scope_depth_--;
}

// A non-void function may not fall through. A loop alone cannot prove this:
// its body might not execute, and break/continue do not terminate a function.
bool Checker::block_terminates(const std::vector<std::shared_ptr<Stmt>>& body) const {
    for (const auto& s : body) {
        if (!s) continue;
        if (s->kind == Stmt::Kind::Break || s->kind == Stmt::Kind::Continue) return false;
        if (stmt_terminates(*s)) return true;
    }
    return false;
}

bool Checker::stmt_terminates(const Stmt& s) const {
    auto terminates = [this](const std::shared_ptr<Block>& block) {
        return block && block_terminates(block->body);
    };
    switch (s.kind) {
    case Stmt::Kind::Return:
        return true;
    case Stmt::Kind::CallStmt:
        return s.call_stmt && s.call_stmt->callee == "exit" && s.call_stmt->args.size() == 1;
    case Stmt::Kind::If: {
        const auto& stmt = *s.if_stmt;
        if (const auto* literal = dynamic_cast<Bool*>(stmt.condition.get()))
            return terminates(literal->value ? stmt.then_block : stmt.else_block);
        return terminates(stmt.then_block) && terminates(stmt.else_block);
    }
    case Stmt::Kind::Match: {
        const auto& stmt = *s.match_stmt;
        if (!exhaustive_matches_.count(&stmt)) return false;
        if (stmt.default_body && !terminates(stmt.default_body)) return false;
        return std::all_of(stmt.cases.begin(), stmt.cases.end(),
                           [&](const MatchCase& c) { return terminates(c.body); });
    }
    case Stmt::Kind::Hot:
        return block_terminates(s.hot.body);
    case Stmt::Kind::Epoch:
        return block_terminates(s.epoch.body);
    default:
        return false;
    }
}

void Checker::check_stmt(Stmt& s) {
    switch (s.kind) {
    case Stmt::Kind::Let: {
        std::string t = s.let.var_type;
        if (t.empty()) {
            t = infer(s.let.value.get());
            // An untyped integer literal over i32 max cannot be stored as int.
            if (t == "int") {
                unsigned long long v; bool neg;
                if (unbox_int_literal(s.let.value.get(), v, neg))
                    constant_fits("int", s.let.value.get());
            }
        } else if (!assignable_expr(t, s.let.value.get())) {
            error("let initialiser type mismatch", s.line, s.col);
        }
        declare_var(s.let.name, t, s.line, s.col);
        break;
    }
    case Stmt::Kind::Epoch:
        if (hot_depth_ > 0)
            error("epoch inside hot region is not allowed", s.line, s.col);
        check_epoch(s.epoch);
        break;
    case Stmt::Kind::Hot:
        hot_depth_++;
        check_block(s.hot.body);
        hot_depth_--;
        break;
    case Stmt::Kind::Print:
        for (auto& a : s.print.args) {
            if (contains_payload_enum(infer(a.get())))
                error("print enum payloads through match", a->line, a->col);
        }
        break;
    case Stmt::Kind::If:
        infer(s.if_stmt->condition.get());
        check_block(s.if_stmt->then_block->body);
        if (s.if_stmt->else_block) check_block(s.if_stmt->else_block->body);
        break;
    case Stmt::Kind::Match:
        if (s.match_stmt) {
            const std::string scrut_type = infer(s.match_stmt->scrutinee.get());
            if (payload_enums_.count(scrut_type)) {
                const int origin = arena_origin(s.match_stmt->scrutinee.get());
                std::set<std::string> seen;
                for (auto& arm : s.match_stmt->cases) {
                    auto p = check_payload_pattern(scrut_type, arm.value.get());
                    if (p.variant.empty()) continue;
                    if (!seen.insert(p.variant).second)
                        error("duplicate case '" + p.variant + "' in match", arm.value->line, arm.value->col);
                    with_payload_binding(p, origin, arm.value->line, arm.value->col,
                                         [&] { check_block(arm.body->body); });
                }
                if (s.match_stmt->default_body) check_block(s.match_stmt->default_body->body);
                if (check_payload_coverage(scrut_type, seen, static_cast<bool>(s.match_stmt->default_body), s.line, s.col))
                    exhaustive_matches_.insert(s.match_stmt.get());
                break;
            }
            // Track covered variants when the scrutinee is an enum, so an
            // exhaustive match can be accepted and a missing one rejected.
            std::vector<std::string> covered;
            bool is_enum = enums_.count(scrut_type) > 0;
            bool has_default = s.match_stmt->default_body.get() != nullptr;
            for (auto& c : s.match_stmt->cases) {
                const std::string vt = infer(c.value.get());
                if (vt != scrut_type && !vt.empty() && !scrut_type.empty()) {
                    // Allow an enum variant lowered from its enum name to the
                    // same enum type — both infer to the enum name, so this only
                    // surfaces genuine type mismatches.
                    error("match case type mismatch", c.value->line, c.value->col);
                }
                check_block(c.body->body);
                // Track enum variants covered by this case.
                if (is_enum) {
                    if (auto* ma = dynamic_cast<MemberAccess*>(c.value.get())) {
                        if (auto* v = dynamic_cast<Variable*>(ma->object.get()))
                            if (v->name == scrut_type)
                                covered.push_back(ma->member);
                    }
                }
            }
            if (s.match_stmt->default_body) check_block(s.match_stmt->default_body->body);
            // Retain exhaustiveness for return analysis while local enum names
            // and types are still available to this semantic pass.
            bool exhaustive = has_default;
            if (is_enum && !has_default) {
                exhaustive = true;
                for (const auto& v : enums_.at(scrut_type)) {
                    if (std::find(covered.begin(), covered.end(), v) == covered.end()) {
                        error("non-exhaustive match on " + scrut_type + ": missing variant '" + v + "'", s.line, s.col);
                        exhaustive = false;
                        break;
                    }
                }
            }
            if (exhaustive) exhaustive_matches_.insert(s.match_stmt.get());
            // Reject duplicate cases for enum scrutinees.
            if (is_enum) {
                std::set<std::string> seen;
                for (const auto& v : covered) {
                    if (seen.count(v)) {
                        error("duplicate case '" + v + "' in match", s.line, s.col);
                        break;
                    }
                    seen.insert(v);
                }
            }
        }
        break;
    case Stmt::Kind::While:
        loop_depth_++;
        infer(s.while_stmt->condition.get());
        check_block(s.while_stmt->body->body);
        loop_depth_--;
        break;
    case Stmt::Kind::For:
        loop_depth_++;
        scopes_.push_back({});
        if (s.for_stmt->init) check_stmt(*s.for_stmt->init);
        infer(s.for_stmt->condition.get());
        if (s.for_stmt->step) check_stmt(*s.for_stmt->step);
        check_block(s.for_stmt->body->body);
        scopes_.pop_back();
        loop_depth_--;
        break;
    case Stmt::Kind::ForIn: {
        loop_depth_++;
        scopes_.push_back({});
        std::string it = infer(s.for_in_stmt->iterable.get());
        if (it.empty() || (!is_slice(it) && !is_fixed_array(it)))
            error("for-in requires an array", s.line, s.col);
        declare_var(s.for_in_stmt->var, element_type(it), s.line, s.col);
        check_block(s.for_in_stmt->body->body);
        scopes_.pop_back();
        loop_depth_--;
        break;
    }
    case Stmt::Kind::Return: {
        if (!current_fn_) break; // top-level return not produced by the parser
        Expr* rv = s.return_stmt->value.get();
        auto it = funcs_.find(*current_fn_);
        if (it != funcs_.end()) {
            const auto& type = it->second.return_type;
            if (!rv && !type.empty())
                error("return requires a value of type " + type, s.line, s.col);
            else if (!assignable_expr(type, rv))
                error("return value does not match function return type", s.line, s.col);
        }
        if (epoch_depth_ > 0 && rv) {
            // Only arena-linked values (slices, arrays, strings, structs with
            // such fields) are forbidden. Primitives (int, float, bool) live
            // in registers and are safe to return.
            if (is_arena_linked_expr(rv)) {
                error("cannot return arena-allocated value from epoch", s.line, s.col);
            }
        }
        break;
    }
    case Stmt::Kind::Assign: {
        Assign* a = s.assign_stmt.get();
        std::string target_ty = infer(a->name.get());
        if (is_enum_variant_expr(a->name.get()))
            error("cannot assign to an enum variant", s.line, s.col);
        if (a->op != "=" && !is_numeric(target_ty))
            error("compound assignment requires a numeric target", s.line, s.col);
        if (!target_ty.empty() && !assignable_expr(target_ty, a->value.get()))
            error("cannot assign value of incompatible type", s.line, s.col);
        check_escapes_target(a->name.get(), a->value.get());
        // Track param escape: if value is a function parameter and target is
        // in an outer scope, mark the parameter as escaping.
        if (current_fn_ && a->op == "=") {
            if (auto* v = dynamic_cast<Variable*>(a->value.get())) {
                auto fn_it = funcs_.find(*current_fn_);
                if (fn_it != funcs_.end()) {
                    for (size_t i = 0; i < fn_it->second.params.size(); ++i) {
                        if (fn_it->second.params[i].name == v->name) {
                            int target_depth = scope_depth_target(a->name.get());
                            int param_depth = scope_depth_of_.count(v->name)
                                ? scope_depth_of_[v->name] : -1;
                            if (target_depth >= 0 && target_depth < param_depth) {
                                fn_it->second.escaping_params.insert((int)i);
                            }
                        }
                    }
                }
            }
        }
        break;
    }
    case Stmt::Kind::FuncDecl: {
        scope_depth_++;
        scopes_.push_back({});
        SemaFn& fn = funcs_[s.func_decl->name];
        for (const Param& p : fn.params) {
            declare_var(p.name, p.var_type, s.line, s.col);
        }
        current_fn_ = &s.func_decl->name;
        // Check body directly (not via check_block) to keep params at same scope depth.
        for (auto& stmt : s.func_decl->body->body) check_stmt(*stmt);
        if (!fn.return_type.empty() && !block_terminates(s.func_decl->body->body))
            error("function '" + s.func_decl->name + "' may reach the end without returning " + fn.return_type,
                  s.line, s.col);
        current_fn_ = nullptr;
        scopes_.pop_back();
        scope_depth_--;
        break;
    }
    case Stmt::Kind::Defer: {
        auto* call = s.deferred_call.get();
        if (!call) {
            error("defer requires a direct function call", s.line, s.col);
            break;
        }
        if (!call->explicit_ref_args.empty()) {
            error("defer does not allow explicit ref arguments", s.line, s.col);
            break;
        }
        const auto result = infer(call);
        if (call->callee == "file_close") break;
        auto found = funcs_.find(call->callee);
        if (builtins().count(call->callee) || found == funcs_.end() || !result.empty()) {
            error("defer requires a declared void function or file_close", s.line, s.col);
            break;
        }
        for (const auto& param : found->second.params) {
            if (param.is_ref || (!is_numeric(param.var_type) && param.var_type != "bool")) {
                error("defer parameters must be numeric or bool and passed by value", s.line, s.col);
                break;
            }
        }
        break;
    }
    case Stmt::Kind::CallStmt:
        if (s.call_stmt && aevix_builtin_sum::is_kind(check_call(s.call_stmt.get()), "Result"))
            error("unused Result: match it or return it explicitly", s.line, s.col);
        break;
    case Stmt::Kind::StructDecl:
        break; // collected in pass 1
    case Stmt::Kind::EnumDecl:
        break; // collected in pass 1, which registers the enum variants
    case Stmt::Kind::Break:
    case Stmt::Kind::Continue:
        if (loop_depth_ == 0)
            error("break/continue outside of loop", s.line, s.col);
        break;
    }
}

// ---------------------------------------------------------------------------

/**
 * Reports the first `func` declaration that is not a direct child of the
 * program. Only such functions are registered below, so a nested one would
 * be missing from funcs_ and every call to it would fail later with a
 * message that blames the wrong line.
 */
bool Checker::check_func_placement(const std::vector<std::shared_ptr<Stmt>>& body, bool top_level) {
    for (auto& s : body)
        if (!check_func_placement(*s, top_level)) return false;
    return true;
}

bool Checker::check_func_placement(const Stmt& s, bool top_level) {
    if (s.kind == Stmt::Kind::FuncDecl) {
        if (!top_level) {
            error("function declarations are only allowed at the top level", s.line, s.col);
            return false;
        }
        return check_func_placement(s.func_decl->body->body, false);
    }
    switch (s.kind) {
    case Stmt::Kind::Hot:
        return check_func_placement(s.hot.body, false);
    case Stmt::Kind::Epoch:
        return check_func_placement(s.epoch.body, false);
    case Stmt::Kind::If:
        if (!check_func_placement(s.if_stmt->then_block->body, false)) return false;
        if (s.if_stmt->else_block)
            return check_func_placement(s.if_stmt->else_block->body, false);
        return true;
    case Stmt::Kind::While:
        return check_func_placement(s.while_stmt->body->body, false);
    case Stmt::Kind::For:
        if (s.for_stmt->init && !check_func_placement(*s.for_stmt->init, false)) return false;
        if (s.for_stmt->step && !check_func_placement(*s.for_stmt->step, false)) return false;
        return check_func_placement(s.for_stmt->body->body, false);
    case Stmt::Kind::ForIn:
        return check_func_placement(s.for_in_stmt->body->body, false);
    default:
        return true;
    }
}

bool Checker::run() {
    for (const auto& declaration : native_signatures_) {
        const auto& name = declaration.first;
        if (builtins().count(name) || is_conversion(name)) {
            error("native symbol '" + name + "' conflicts with a builtin", 0, 0);
        }
    }
    for (size_t i = 0; i < program_.body.size(); ++i) {
        current_file_ = source_for(i);
        if (!check_func_placement(*program_.body[i], true)) {
            emit_diagnostics();
            return false;
        }
    }
    for (size_t i = 0; i < program_.body.size(); ++i) {
        current_file_ = source_for(i);
        auto& s = program_.body[i];
        auto check_native_collision = [&](const std::string& name, const char* kind) {
            if (native_signatures_.count(name)) {
                error("native symbol '" + name + "' conflicts with " + kind, s->line, s->col);
            }
        };
        switch (s->kind) {
        case Stmt::Kind::Let:
            check_native_collision(s->let.name, "a global binding");
            break;
        case Stmt::Kind::FuncDecl:
            check_native_collision(s->func_decl->name, "an Aevix function");
            for (const Param& p : s->func_decl->params)
                if (p.is_ref && is_slice(p.var_type))
                    error("open array parameters cannot be passed by reference", s->line, s->col);
            {
                auto result = funcs_.emplace(s->func_decl->name,
                            SemaFn{s->func_decl->params, s->func_decl->return_type, {}, s->line, s->col});
                if (!result.second) {
                    std::string msg = "redeclaration of function '" + s->func_decl->name + "'";
                    if (result.first->second.line > 0)
                        msg += " (first declared at " + std::to_string(result.first->second.line) + ":" +
                                std::to_string(result.first->second.col) + ")";
                    error(msg, s->line, s->col);
                }
            }
            break;
        case Stmt::Kind::StructDecl:
            check_native_collision(s->struct_decl->name, "an Aevix struct");
            {
                auto result = structs_.emplace(s->struct_decl->name,
                            SemaStruct{s->struct_decl->fields, s->line, s->col});
                if (!result.second) {
                    std::string msg = "redeclaration of struct '" + s->struct_decl->name + "'";
                    if (result.first->second.line > 0)
                        msg += " (first declared at " + std::to_string(result.first->second.line) + ":" +
                                std::to_string(result.first->second.col) + ")";
                    error(msg, s->line, s->col);
                }
            }
            break;
        case Stmt::Kind::EnumDecl: {
            if (!s->enum_decl) break;
            const EnumDecl* e = s->enum_decl.get();
            check_native_collision(e->name, "an Aevix enum");
            if (!enums_.emplace(e->name, e->variants).second) {
                error("redeclaration of enum '" + e->name + "'", s->line, s->col);
                break;
            }
            std::set<std::string> seen;
            const bool tagged = std::any_of(e->payload_types.begin(), e->payload_types.end(),
                                            [](const std::string& t) { return !t.empty(); });
            for (std::size_t i = 0; i < e->variants.size(); ++i) {
                const auto& v = e->variants[i];
                if (!seen.insert(v).second) error("duplicate enum variant", s->line, s->col);
                if (!tagged) continue;
                const auto& payload = e->payload_types[i];
                payload_enums_[e->name][v] = payload;
            }
            break;
        }
        default:
            break;
        }
    }
    // Validate after collecting all enum declarations so nominal error kinds
    // are independent of source/module order. Records are allowed only
    // when all their fields are primitive or unit enum values; nested
    // sums and recursive by-value layouts remain outside this contract.
    for (size_t i = 0; i < program_.body.size(); ++i) {
        const auto& stmt = *program_.body[i];
        if (stmt.kind != Stmt::Kind::EnumDecl || !stmt.enum_decl) continue;
        current_file_ = source_for(i);
        for (const auto& payload : stmt.enum_decl->payload_types) {
            if (payload.empty() || is_primitive(payload) ||
                (is_slice(payload) && is_primitive(element_type(payload))) ||
                (enums_.count(payload) && !payload_enums_.count(payload)) ||
                is_plain_payload_record(payload))
                continue;
            error("unsupported enum payload type", stmt.line, stmt.col);
        }
    }
    // Type/function/enum names share one namespace.
    for (const auto& e : enums_) {
        if (funcs_.count(e.first) || structs_.count(e.first)) {
            error("enum name conflicts with an existing function or struct", 0, 0);
            break;
        }
    }
    scopes_.push_back({});
    for (size_t i = 0; i < program_.body.size(); ++i) {
        current_file_ = source_for(i);
        auto& stmt = *program_.body[i];
        const std::string* name = nullptr;
        if (stmt.func_decl) name = &stmt.func_decl->name;
        if (stmt.struct_decl) name = &stmt.struct_decl->name;
        if (name) {
            const auto context = generic_origins_.find(*name);
            if (context != generic_origins_.end()) active_generic_ = &context->second;
        }
        check_stmt(stmt);
        active_generic_ = nullptr;
    }
    scopes_.pop_back();
    emit_diagnostics();
    return !diags_.has_errors();
}

// Legacy ASTs can still be checked without a companion file. Reject malformed
// metadata rather than attaching positions from a partially decoded map.
static std::vector<std::string> read_sources(const std::string& ast_path, size_t count) {
    std::ifstream raw(ast_path + ".sources.json");
    if (!raw) return {};
    try {
        const auto data = json::parse(raw);
        if (!data.is_object() || data.value("version", 0) != 1 ||
            !data.contains("sources") || !data["sources"].is_array() ||
            data["sources"].size() != count) return {};
        auto sources = data["sources"].get<std::vector<std::string>>();
        for (const auto& source : sources)
            if (!std::filesystem::path(source).is_absolute()) return {};
        return sources;
    } catch (const json::exception&) {
        return {};
    }
}

static GenericOrigins read_generic_origins(const std::string& ast_path) {
    std::ifstream raw(ast_path + ".sources.json");
    if (!raw) return {};
    try {
        const auto data = json::parse(raw);
        if (!data.is_object() || data.value("version", 0) != 1 ||
            !data.contains("generic_origins") || !data["generic_origins"].is_array() ||
            data["generic_origins"].size() > 128) return {};
        GenericOrigins result;
        for (const auto& entry : data["generic_origins"]) {
            const auto symbol = entry.at("symbol").get<std::string>();
            GenericDiagnosticOrigin origin;
            origin.spelling = entry.at("spelling").get<std::string>();
            origin.use_path = entry.at("use_path").get<std::string>();
            origin.decl_path = entry.at("decl_path").get<std::string>();
            origin.use_line = entry.at("use_line").get<int>();
            origin.use_col = entry.at("use_col").get<int>();
            origin.decl_line = entry.at("decl_line").get<int>();
            origin.decl_col = entry.at("decl_col").get<int>();
            if (symbol.empty() || symbol.size() > 8192 || origin.spelling.empty() || origin.spelling.size() > 8192 ||
                origin.use_path.size() > 4096 || origin.decl_path.size() > 4096 ||
                !std::filesystem::path(origin.use_path).is_absolute() ||
                !std::filesystem::path(origin.decl_path).is_absolute() ||
                origin.use_line <= 0 || origin.use_col <= 0 || origin.decl_line <= 0 || origin.decl_col <= 0 ||
                !result.emplace(symbol, std::move(origin)).second) return {};
        }
        return result;
    } catch (const json::exception&) {
        return {};
    }
}

int main(int argc, char** argv) {
    if (argc < 2) {
        std::cerr << "usage: aevix-sema <ast.json> [source.aev] "
                     "[--json-diagnostics] [--native-signatures <path>]\n";
        return 2;
    }
    bool machine_output = false;
    try {
        const auto args = aevix::parse_native_driver_args(argc, argv, true);
        machine_output = args.json_diagnostics;
        const auto signatures = aevix::read_native_signatures(args.signatures);
        Program program = parse_json(argv[1]); // exits on parse/schema failure
        Checker checker(program, signatures);
        checker.set_sources(read_sources(argv[1], program.body.size()));
        checker.set_generic_origins(read_generic_origins(argv[1]));
        checker.set_machine_output(machine_output);
        if (!args.source.empty()) checker.set_file(args.source);
        return checker.run() ? 0 : 1;
    } catch (const std::exception& e) {
        if (machine_output) {
            const json diagnostic = {{"severity", "error"}, {"message", e.what()}};
            const json report = {{"diagnostics", json::array({diagnostic})}};
            std::cerr << report.dump(-1, ' ', false, json::error_handler_t::replace) << '\n';
        } else {
            std::cerr << "error: " << e.what() << '\n';
        }
        return 1;
    }
}
