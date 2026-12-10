// ============================================================================
// Aevix Backend: LLVM IR Code Generation
//
// This module handles the transformation of the Aevix AST into LLVM Intermediate
// Representation (IR). It manages variable scoping, type checking, and emits
// the final machine-executable code.
// ============================================================================
#include "codegen.hpp"
#include "builtin_sum_name.hpp"
#include "task_policy.hpp"
#include "conversions.hpp"
#include "sos_context.hpp"
#include "llvm/IR/LLVMContext.h"
#include "llvm/IR/IRBuilder.h"
#include "llvm/IR/Module.h"
#include "llvm/IR/Verifier.h"
#include "llvm/IR/Intrinsics.h"
#include "llvm/Support/TargetSelect.h"
#include "llvm/TargetParser/Host.h"
#include "llvm/TargetParser/Triple.h"
#include <algorithm>
#include <cstdlib>
#include <cmath>
#include <cstdint>
#include <iostream>
#include <limits>
#include <map>
#include <stack>
#include <string_view>

namespace {
// Tracks how many loop bodies are open while statements are generated.
// A software prefetch inside a loop body is a call, and any call makes LLVM's
// vectorizer reject the whole loop. The vectorized form is far faster than a
// prefetch hint, so prefetch emission is suppressed while a loop is open.
struct LoopDepthGuard {
    int& depth;
    explicit LoopDepthGuard(int& d) : depth(d) { ++depth; }
    ~LoopDepthGuard() { --depth; }
};
// Allow only operations that cannot expose or change the address of the
// induction variable. New expression/statement kinds are denied by default.
bool hot_bounds_read(const Expr* expr) {
    if (dynamic_cast<const Variable*>(expr) || dynamic_cast<const Number*>(expr)) return true;
    if (auto* index = dynamic_cast<const Index*>(expr)) {
        return dynamic_cast<const Variable*>(index->object.get())
            && hot_bounds_read(index->index.get());
    }
    const auto operands_are_reads = [](const auto* binary) {
        return hot_bounds_read(binary->left.get()) && hot_bounds_read(binary->right.get());
    };
    if (auto* binary = dynamic_cast<const Add*>(expr)) return operands_are_reads(binary);
    if (auto* binary = dynamic_cast<const Sub*>(expr)) return operands_are_reads(binary);
    if (auto* binary = dynamic_cast<const Mul*>(expr)) return operands_are_reads(binary);
    if (auto* binary = dynamic_cast<const Div*>(expr)) return operands_are_reads(binary);
    if (auto* binary = dynamic_cast<const Mod*>(expr)) return operands_are_reads(binary);
    if (auto* neg = dynamic_cast<const Neg*>(expr)) return hot_bounds_read(neg->value.get());
    return false;
}

unsigned hot_bounds_limit(const For& loop) {
    if (!loop.init || loop.init->kind != Stmt::Kind::Let || !loop.body
        || !loop.step || loop.step->kind != Stmt::Kind::Assign || !loop.step->assign_stmt) return 0;
    const auto& init = loop.init->let;
    const auto* zero = dynamic_cast<const Number*>(init.value.get());
    if (init.var_type != "int" || !zero || zero->value != 0) return 0;

    const auto* cond = dynamic_cast<const CmpOp*>(loop.condition.get());
    if (!cond || cond->op != "<") return 0;
    const auto* counter = dynamic_cast<const Variable*>(cond->left.get());
    const auto* limit = dynamic_cast<const Number*>(cond->right.get());
    if (!counter || counter->name != init.name || !limit || limit->value == 0
        || limit->value > std::numeric_limits<std::int32_t>::max()) return 0;

    const auto& step = *loop.step->assign_stmt;
    const auto* target = dynamic_cast<const Variable*>(step.name.get());
    const auto* one = dynamic_cast<const Number*>(step.value.get());
    if (!target || target->name != init.name || step.op != "+=" || !one || one->value != 1) return 0;

    for (const auto& stmt : loop.body->body) {
        // Only straight-line assignments. No calls, shadowing, control flow,
        // defers, or lvalues that can alias the fresh scalar counter slot.
        if (!stmt || stmt->kind != Stmt::Kind::Assign || !stmt->assign_stmt) return 0;
        const auto& assignment = *stmt->assign_stmt;
        if (auto* var = dynamic_cast<const Variable*>(assignment.name.get())) {
            if (var->name == init.name) return 0;
        } else if (!dynamic_cast<const Index*>(assignment.name.get())
                   || !hot_bounds_read(assignment.name.get())) {
            return 0;
        }
        if (!hot_bounds_read(assignment.value.get())) return 0;
    }
    // Starts at zero; after each body the fixed +1 reaches at most limit,
    // a signed int. The condition makes [0, limit) the body-only range.
    return static_cast<unsigned>(limit->value);
}

// A scratch slice may be addressed only by direct scalar indexing. Fail
// closed on unfamiliar AST nodes rather than infer their aliasing behavior.
class EpochScratchUses {
public:
    explicit EpochScratchUses(const std::string& binding) : binding_(binding) {}

    bool statements(const std::vector<std::shared_ptr<Stmt>>& body, size_t start = 0) const {
        for (size_t i = start; i < body.size(); ++i)
            if (!statement(body[i].get())) return false;
        return true;
    }

private:
    const std::string& binding_;

    bool expression(const Expr* expr, bool allow_index = true) const {
        if (auto* var = dynamic_cast<const Variable*>(expr)) return var->name != binding_;
        if (dynamic_cast<const Number*>(expr) || dynamic_cast<const Float*>(expr)
            || dynamic_cast<const Bool*>(expr) || dynamic_cast<const String*>(expr)) return true;
        if (auto* index = dynamic_cast<const Index*>(expr)) {
            if (auto* var = dynamic_cast<const Variable*>(index->object.get());
                var && var->name == binding_) {
                return allow_index && expression(index->index.get(), allow_index);
            }
            return expression(index->object.get(), false) && expression(index->index.get(), allow_index);
        }
        const auto operands_safe = [&](const auto* binary) {
            return expression(binary->left.get(), allow_index)
                && expression(binary->right.get(), allow_index);
        };
        if (auto* binary = dynamic_cast<const Add*>(expr)) return operands_safe(binary);
        if (auto* binary = dynamic_cast<const Sub*>(expr)) return operands_safe(binary);
        if (auto* binary = dynamic_cast<const Mul*>(expr)) return operands_safe(binary);
        if (auto* binary = dynamic_cast<const Div*>(expr)) return operands_safe(binary);
        if (auto* binary = dynamic_cast<const Mod*>(expr)) return operands_safe(binary);
        if (auto* binary = dynamic_cast<const CmpOp*>(expr)) return operands_safe(binary);
        if (auto* binary = dynamic_cast<const And*>(expr)) return operands_safe(binary);
        if (auto* binary = dynamic_cast<const Or*>(expr)) return operands_safe(binary);
        if (auto* neg = dynamic_cast<const Neg*>(expr)) return expression(neg->value.get(), allow_index);
        if (auto* not_expr = dynamic_cast<const Not*>(expr)) return expression(not_expr->value.get(), allow_index);
        if (auto* call = dynamic_cast<const Call*>(expr)) {
            // No use of scratch inside arguments, even a scalar element: calls
            // may lower lvalue arguments to addresses for ref parameters.
            for (const auto& arg : call->args)
                if (!expression(arg.get(), false)) return false;
            return true;
        }
        return false;
    }

    bool block(const std::shared_ptr<Block>& body) const {
        return !body || statements(body->body);
    }

    bool statement(const Stmt* stmt) const {
        if (!stmt) return false;
        switch (stmt->kind) {
            case Stmt::Kind::Let:
                return stmt->let.name != binding_ && expression(stmt->let.value.get());
            case Stmt::Kind::Assign:
                return stmt->assign_stmt && expression(stmt->assign_stmt->name.get())
                    && expression(stmt->assign_stmt->value.get());
            case Stmt::Kind::If:
                return stmt->if_stmt && expression(stmt->if_stmt->condition.get())
                    && block(stmt->if_stmt->then_block) && block(stmt->if_stmt->else_block);
            case Stmt::Kind::While:
                return stmt->while_stmt && expression(stmt->while_stmt->condition.get())
                    && block(stmt->while_stmt->body);
            case Stmt::Kind::For:
                if (!stmt->for_stmt) return false;
                return (!stmt->for_stmt->init || statement(stmt->for_stmt->init.get()))
                    && (!stmt->for_stmt->condition || expression(stmt->for_stmt->condition.get()))
                    && (!stmt->for_stmt->step || statement(stmt->for_stmt->step.get()))
                    && block(stmt->for_stmt->body);
            case Stmt::Kind::Break:
            case Stmt::Kind::Continue:
                return true;
            case Stmt::Kind::Return:
                return stmt->return_stmt
                    && (!stmt->return_stmt->value || expression(stmt->return_stmt->value.get()));
            case Stmt::Kind::CallStmt:
                return expression(stmt->call_stmt.get());
            case Stmt::Kind::Defer:
                return expression(stmt->deferred_call.get());
            default:
                return false;
        }
    }
};

const New* reusable_epoch_scratch(const Epoch& epoch) {
    if (epoch.body.empty() || !epoch.body.front() || epoch.body.front()->kind != Stmt::Kind::Let)
        return nullptr;
    const auto& binding = epoch.body.front()->let;
    if (!binding.var_type.empty() && binding.var_type != "int[]") return nullptr;
    const auto* alloc = dynamic_cast<const New*>(binding.value.get());
    if (!alloc || alloc->base != "int") return nullptr;
    const auto* count = dynamic_cast<const Number*>(alloc->size.get());
    if (!count || count->value < 1 || count->value > 256) return nullptr;
    return EpochScratchUses(binding.name).statements(epoch.body, 1) ? alloc : nullptr;
}

// Guard the operands after the caller has applied the language's width and
// signedness coercion. LLVM integer division and remainder do not define
// division by zero or signed MIN/-1. Aevix reports both as runtime errors.
llvm::Value* checked_integer_divrem(llvm::IRBuilder<>& b, llvm::Value* lhs,
                                    llvm::Value* rhs, bool is_unsigned,
                                    bool remainder, const llvm::Twine& name) {
    auto* ty = llvm::cast<llvm::IntegerType>(lhs->getType());
    auto* zero = b.CreateICmpEQ(rhs, llvm::ConstantInt::get(ty, 0), "arith.zero");
    auto* invalid = zero;
    if (!is_unsigned) {
        auto* min = b.getInt(llvm::APInt::getSignedMinValue(ty->getBitWidth()));
        auto* minus_one = b.getInt(llvm::APInt::getAllOnes(ty->getBitWidth()));
        auto* overflow = b.CreateAnd(b.CreateICmpEQ(lhs, min), b.CreateICmpEQ(rhs, minus_one),
                                     "arith.overflow");
        invalid = b.CreateOr(zero, overflow, "arith.invalid");
    }
    auto* result_known = llvm::dyn_cast<llvm::ConstantInt>(invalid);
    if (!result_known || !result_known->isZero()) {
        auto* fn = b.GetInsertBlock()->getParent();
        auto& ctx = b.getContext();
        auto* invalid_bb = llvm::BasicBlock::Create(ctx, "arith.fail", fn);
        auto* valid_bb = llvm::BasicBlock::Create(ctx, "arith.ok", fn);
        b.CreateCondBr(invalid, invalid_bb, valid_bb);
        b.SetInsertPoint(invalid_bb);
        auto report = fn->getParent()->getOrInsertFunction(
            "__aevix_invalid_integer_arithmetic",
            llvm::FunctionType::get(b.getVoidTy(), {b.getInt32Ty()}, false));
        auto* reason = b.CreateSelect(zero, b.getInt32(0), b.getInt32(1));
        b.CreateCall(report, {reason});
        b.CreateUnreachable();
        b.SetInsertPoint(valid_bb);
        // An always-invalid operation has no reachable result. Avoid asking
        // LLVM's constant folder to evaluate it even in the dead continuation.
        if (result_known) return llvm::ConstantInt::get(ty, 0);
    }
    if (remainder) {
        return is_unsigned ? b.CreateURem(lhs, rhs, name) : b.CreateSRem(lhs, rhs, name);
    }
    return is_unsigned ? b.CreateUDiv(lhs, rhs, name) : b.CreateSDiv(lhs, rhs, name);
}

// Branch before emitting any potentially invalid LLVM float-to-integer cast.
bool guard_numeric_conversion(llvm::IRBuilder<>& b, llvm::Value* valid) {
    auto* known = llvm::dyn_cast<llvm::ConstantInt>(valid);
    if (known && !known->isZero()) return true;
    auto* fn = b.GetInsertBlock()->getParent();
    auto& ctx = b.getContext();
    auto* good = llvm::BasicBlock::Create(ctx, "cast.ok", fn);
    auto* bad = llvm::BasicBlock::Create(ctx, "cast.fail", fn);
    b.CreateCondBr(valid, good, bad);
    b.SetInsertPoint(bad);
    auto report = fn->getParent()->getOrInsertFunction(
        "__aevix_invalid_numeric_conversion",
        llvm::FunctionType::get(b.getVoidTy(), {}, false));
    b.CreateCall(report, {});
    b.CreateUnreachable();
    b.SetInsertPoint(good);
    return !known;
}

}  // namespace

// ============================================================================
// Lifecycle: Module Setup & Variable Scope Management
// ============================================================================

CodeGenerator::CodeGenerator()
    : context(std::make_unique<llvm::LLVMContext>())
    , module(std::make_unique<llvm::Module>("aevix", *context))
    , builder(std::make_unique<llvm::IRBuilder<>>(*context))
{
    module->setDataLayout("e-m:e-p:64:64-i64:64-n32:64-S128");
    // A target triple feeds the optimizer's cost model: without one, `opt`
    // treats the module as an unknown target and never vectorizes.
    module->setTargetTriple(llvm::Triple(llvm::sys::getDefaultTargetTriple()));
    auto ptr_ty = llvm::PointerType::getUnqual(*context);
    auto func_type = llvm::FunctionType::get(builder->getInt32Ty(), {builder->getInt32Ty(), ptr_ty->getPointerTo()}, false);
    main_func = llvm::Function::Create(func_type, llvm::Function::ExternalLinkage, "main", module.get());
    main_func->getArg(0)->setName("argc");
    main_func->getArg(1)->setName("argv");
    main_entry_block = llvm::BasicBlock::Create(*context, "entry", main_func);
    builder->SetInsertPoint(main_entry_block);

    build_oob_runtime();
    build_arena_runtime();
    build_io_runtime();
    build_conv_runtime();

    if (const char* e = std::getenv("AEVIX_SOS"); e && *e) sos_mode_ = true;
    if (const char* e = std::getenv("AEVIX_SOS_REPORT"); sos_mode_ && e && std::string_view(e) == "1")
        sos_report_ = true;
    named_values.emplace_back();
    named_types.emplace_back();
    var_type_names_.emplace_back();
    ref_scopes_.emplace_back();
}

/**
 * Builds the runtime array bounds-check helper.
 * Prints an error message and exits(1) on out-of-bounds access.
 */
void CodeGenerator::build_oob_runtime() {
    auto i32 = builder->getInt32Ty();
    auto void_ty = llvm::Type::getVoidTy(*context);
    auto ptr_ty = llvm::PointerType::getUnqual(*context);

    llvm::FunctionType* ft = llvm::FunctionType::get(void_ty, {i32, i32}, false);
    oob_func = llvm::Function::Create(ft, llvm::Function::ExternalLinkage, "__aevix_oob", module.get());

    auto body = llvm::BasicBlock::Create(*context, "entry", oob_func);
    llvm::IRBuilder<> tmp(*context);
    tmp.SetInsertPoint(body);

    auto fmt = tmp.CreateGlobalString("array index %d out of bounds (size %d)\n", "oob_fmt");

    llvm::FunctionType* printf_ft = llvm::FunctionType::get(i32, {ptr_ty}, true);
    module->getOrInsertFunction("printf", printf_ft);
    auto printf_fn = module->getFunction("printf");
    tmp.CreateCall(printf_fn, {fmt, oob_func->arg_begin(), oob_func->arg_begin() + 1});

    llvm::FunctionType* exit_ft = llvm::FunctionType::get(void_ty, {i32}, false);
    module->getOrInsertFunction("exit", exit_ft);
    auto exit_fn = module->getFunction("exit");
    exit_fn->addFnAttr(llvm::Attribute::NoReturn);
    tmp.CreateCall(exit_fn, {tmp.getInt32(1)});
    tmp.CreateUnreachable();
}

/**
 * Declares the arena (bump allocator) runtime, defined in aevix_runtime.c.
 * __aevix_alloc(bytes) hands out memory in O(1) by bumping a chunked virtual
 * mapping forward; memory is never freed individually. Epochs save/restore the
 * bump state, which logically rolls back every allocation made in between.
 */
void CodeGenerator::build_arena_runtime() {
    auto i32 = builder->getInt32Ty();
    auto void_ty = llvm::Type::getVoidTy(*context);
    auto ptr_ty = llvm::PointerType::getUnqual(*context);

    // __aevix_alloc(i32 bytes) -> ptr  (returns 16-byte aligned memory)
    auto alloc_ft = llvm::FunctionType::get(ptr_ty, {i32}, false);
    alloc_func = llvm::Function::Create(alloc_ft, llvm::Function::ExternalLinkage, "__aevix_alloc", module.get());

    // __aevix_epoch_begin() -> i32  (returns a frame token)
    auto begin_ft = llvm::FunctionType::get(i32, {}, false);
    epoch_begin_func = llvm::Function::Create(begin_ft, llvm::Function::ExternalLinkage, "__aevix_epoch_begin", module.get());

    // __aevix_epoch_end(i32 frame)  (restores the saved chunk and offset)
    auto end_ft = llvm::FunctionType::get(void_ty, {i32}, false);
    epoch_end_func = llvm::Function::Create(end_ft, llvm::Function::ExternalLinkage, "__aevix_epoch_end", module.get());

    // __aevix_str_eq(ptr a, i32 alen, ptr b, i32 blen) -> i1  (content compare)
    auto str_eq_ft = llvm::FunctionType::get(builder->getInt1Ty(), {ptr_ty, i32, ptr_ty, i32}, false);
    str_eq_func = llvm::Function::Create(str_eq_ft, llvm::Function::ExternalLinkage, "__aevix_str_eq", module.get());

    // @llvm.prefetch(ptr, rw, locality, cache_type) — used inside hot regions
    // to bring array data into L1 before the loop body reads it.
    // rw=0 (read), locality=3 (L1), cache_type=1 (data cache).
    auto prefetch_ft = llvm::FunctionType::get(
        llvm::Type::getVoidTy(*context),
        {ptr_ty, builder->getInt32Ty(), builder->getInt32Ty(), builder->getInt32Ty()},
        false);
    prefetch_func = llvm::Function::Create(prefetch_ft, llvm::Function::ExternalLinkage,
                                           "llvm.prefetch", module.get());
}

/**
 * Declares the I/O runtime: program arguments, exit code and file read/write,
 * backed by libc. Read/write live in aevix_runtime.c; the rest are stdlib.
 */
void CodeGenerator::build_io_runtime() {
    auto i32 = builder->getInt32Ty();
    auto void_ty = llvm::Type::getVoidTy(*context);
    auto ptr_ty = llvm::PointerType::getUnqual(*context);

    // Args for the Aevix program: copies of argc/argv live in globals so any
    // function (not just hot) can call argc() and arg(i).
    argc_global = new llvm::GlobalVariable(*module, i32, false,
        llvm::GlobalValue::InternalLinkage, builder->getInt32(0), "__aevix_argc");
    argv_global = new llvm::GlobalVariable(*module, ptr_ty->getPointerTo(), false,
        llvm::GlobalValue::InternalLinkage, llvm::ConstantPointerNull::get(ptr_ty->getPointerTo()), "__aevix_argv");

    // strlen(ptr) -> i32
    auto strlen_ft = llvm::FunctionType::get(i32, {ptr_ty}, false);
    strlen_func = llvm::Function::Create(strlen_ft, llvm::Function::ExternalLinkage, "strlen", module.get());

    // exit(i32) (noreturn) — reuse the declaration made by build_oob_runtime.
    auto exit_ft = llvm::FunctionType::get(void_ty, {i32}, false);
    module->getOrInsertFunction("exit", exit_ft);
    exit_func = module->getFunction("exit");
    exit_func->addFnAttr(llvm::Attribute::NoReturn);

    // __aevix_read_file(ptr path, ptr* out_ptr, ptr* out_len)
    // Fills out_ptr/out_len with arena-backed file contents; empty on failure.
    auto pp_ty = llvm::PointerType::getUnqual(ptr_ty);
    auto read_ft = llvm::FunctionType::get(void_ty, {ptr_ty, pp_ty, pp_ty}, false);
    read_file_func = llvm::Function::Create(read_ft, llvm::Function::ExternalLinkage, "__aevix_read_file", module.get());

    // __aevix_write_file(ptr path, ptr data, i32 len) -> i32 (1 = ok)
    auto write_ft = llvm::FunctionType::get(i32, {ptr_ty, ptr_ty, i32}, false);
    write_file_func = llvm::Function::Create(write_ft, llvm::Function::ExternalLinkage, "__aevix_write_file", module.get());

    // __aevix_read_line(ptr* out_ptr, ptr* out_len) — one line from stdin; "" on EOF.
    auto line_ft = llvm::FunctionType::get(void_ty, {pp_ty, pp_ty}, false);
    read_line_func = llvm::Function::Create(line_ft, llvm::Function::ExternalLinkage, "__aevix_read_line", module.get());
}

/**
 * Declares the string conversion runtime, defined in aevix_runtime.c: parsing a
 * slice into a number, formatting numbers into arena strings, and substr. All
 * string-producing helpers write into (ptr* out_ptr, i32* out_len) like read().
 */
void CodeGenerator::build_conv_runtime() {
    auto i32 = builder->getInt32Ty();
    auto void_ty = llvm::Type::getVoidTy(*context);
    auto ptr_ty = llvm::PointerType::getUnqual(*context);
    auto pp_ty = llvm::PointerType::getUnqual(ptr_ty);

    // __aevix_parse_int(ptr s, i32 len) -> i32
    auto int_ft = llvm::FunctionType::get(i32, {ptr_ty, i32}, false);
    to_int_func = llvm::Function::Create(int_ft, llvm::Function::ExternalLinkage, "__aevix_parse_int", module.get());

    // __aevix_parse_double(ptr s, i32 len) -> double
    auto dbl_ty = builder->getDoubleTy();
    auto dbl_ft = llvm::FunctionType::get(dbl_ty, {ptr_ty, i32}, false);
    to_float_func = llvm::Function::Create(dbl_ft, llvm::Function::ExternalLinkage, "__aevix_parse_double", module.get());

    // __aevix_int_to_str(i32 n, ptr* out_ptr, i32* out_len)
    auto str_out_ft = llvm::FunctionType::get(void_ty, {i32, pp_ty, pp_ty}, false);
    int_to_str_func = llvm::Function::Create(str_out_ft, llvm::Function::ExternalLinkage, "__aevix_int_to_str", module.get());

    // __aevix_double_to_str(double d, ptr* out_ptr, i32* out_len)
    auto dstr_out_ft = llvm::FunctionType::get(void_ty, {dbl_ty, pp_ty, pp_ty}, false);
    double_to_str_func = llvm::Function::Create(dstr_out_ft, llvm::Function::ExternalLinkage, "__aevix_double_to_str", module.get());

    // __aevix_i64_to_str(i64 n, ptr* out_ptr, i32* out_len)
    // __aevix_u64_to_str(i64 n, ptr* out_ptr, i32* out_len)
    auto i64_ty = builder->getInt64Ty();
    auto i64_str_ft = llvm::FunctionType::get(void_ty, {i64_ty, pp_ty, pp_ty}, false);
    i64_to_str_func = llvm::Function::Create(i64_str_ft, llvm::Function::ExternalLinkage, "__aevix_i64_to_str", module.get());
    u64_to_str_func = llvm::Function::Create(i64_str_ft, llvm::Function::ExternalLinkage, "__aevix_u64_to_str", module.get());

    // __aevix_substr(ptr s, i32 len, i32 start, i32 count, ptr* out_ptr, i32* out_len)
    auto sub_ft = llvm::FunctionType::get(void_ty, {ptr_ty, i32, i32, i32, pp_ty, pp_ty}, false);
    substr_func = llvm::Function::Create(sub_ft, llvm::Function::ExternalLinkage, "__aevix_substr", module.get());

    // __aevix_split(ptr s, i32 slen, ptr sep, i32 seplen, ptr* out_ptr, i32* out_len)
    // out_ptr receives a string[] slice: { string*, i32 } in arena memory.
    auto split_ft = llvm::FunctionType::get(void_ty, {ptr_ty, i32, ptr_ty, i32, pp_ty, pp_ty}, false);
    split_func = llvm::Function::Create(split_ft, llvm::Function::ExternalLinkage, "__aevix_split", module.get());

    // aevix_rand(i32 max) -> i32
    auto rand_ft = llvm::FunctionType::get(i32, {i32}, false);
    rand_func = llvm::Function::Create(rand_ft, llvm::Function::ExternalLinkage, "aevix_rand", module.get());

    // String builtins
    // __aevix_trim(ptr s, i32 len, ptr* out, i32* out_len)
    auto trim_ft = llvm::FunctionType::get(void_ty, {ptr_ty, i32, pp_ty, pp_ty}, false);
    trim_func = llvm::Function::Create(trim_ft, llvm::Function::ExternalLinkage, "__aevix_trim", module.get());

    // __aevix_contains(ptr hay, i32 hlen, ptr ndl, i32 nlen) -> i32
    auto contains_ft = llvm::FunctionType::get(i32, {ptr_ty, i32, ptr_ty, i32}, false);
    contains_func = llvm::Function::Create(contains_ft, llvm::Function::ExternalLinkage, "__aevix_contains", module.get());

    // __aevix_replace(ptr s, i32 slen, ptr old, i32 olen, ptr nw, i32 nlen, ptr* out, i32* out_len)
    auto replace_ft = llvm::FunctionType::get(void_ty, {ptr_ty, i32, ptr_ty, i32, ptr_ty, i32, pp_ty, pp_ty}, false);
    replace_func = llvm::Function::Create(replace_ft, llvm::Function::ExternalLinkage, "__aevix_replace", module.get());

    // __aevix_upper(ptr s, i32 len, ptr* out, i32* out_len)
    auto upper_ft = llvm::FunctionType::get(void_ty, {ptr_ty, i32, pp_ty, pp_ty}, false);
    upper_func = llvm::Function::Create(upper_ft, llvm::Function::ExternalLinkage, "__aevix_upper", module.get());

    // __aevix_lower(ptr s, i32 len, ptr* out, i32* out_len)
    auto lower_ft = llvm::FunctionType::get(void_ty, {ptr_ty, i32, pp_ty, pp_ty}, false);
    lower_func = llvm::Function::Create(lower_ft, llvm::Function::ExternalLinkage, "__aevix_lower", module.get());

    // __aevix_startswith(ptr s, i32 slen, ptr pre, i32 plen) -> i32
    auto startswith_ft = llvm::FunctionType::get(i32, {ptr_ty, i32, ptr_ty, i32}, false);
    startswith_func = llvm::Function::Create(startswith_ft, llvm::Function::ExternalLinkage, "__aevix_startswith", module.get());

    // __aevix_endswith(ptr s, i32 slen, ptr suf, i32 slen2) -> i32
    auto endswith_ft = llvm::FunctionType::get(i32, {ptr_ty, i32, ptr_ty, i32}, false);
    endswith_func = llvm::Function::Create(endswith_ft, llvm::Function::ExternalLinkage, "__aevix_endswith", module.get());

    // __aevix_char_at(ptr s, i32 slen, i32 idx, ptr* out, i32* out_len)
    auto char_at_ft = llvm::FunctionType::get(void_ty, {ptr_ty, i32, i32, pp_ty, pp_ty}, false);
    char_at_func = llvm::Function::Create(char_at_ft, llvm::Function::ExternalLinkage, "__aevix_char_at", module.get());

    auto byte_at_ft = llvm::FunctionType::get(i32, {ptr_ty, i32, i32}, false);
    byte_at_func = llvm::Function::Create(byte_at_ft, llvm::Function::ExternalLinkage, "__aevix_byte_at", module.get());

    // __aevix_str_hash(ptr s, i32 len) -> i32 (FNV-1a, non-negative)
    auto str_hash_ft = llvm::FunctionType::get(i32, {ptr_ty, i32}, false);
    str_hash_func = llvm::Function::Create(str_hash_ft, llvm::Function::ExternalLinkage, "__aevix_str_hash", module.get());

    // __aevix_join(ptr sep, i32 seplen, ptr arr, i32 count, ptr* out, i32* out_len)
    auto join_ft = llvm::FunctionType::get(void_ty, {ptr_ty, i32, ptr_ty, i32, pp_ty, pp_ty}, false);
    join_func = llvm::Function::Create(join_ft, llvm::Function::ExternalLinkage, "__aevix_join", module.get());

    // Float math intrinsics - use LLVM intrinsics to avoid calling convention issues
    // These will be lowered to native instructions or library calls by LLVM

    // aevix_assert(i32 cond)
    auto assert_ft = llvm::FunctionType::get(void_ty, {i32}, false);
    assert_func = llvm::Function::Create(assert_ft, llvm::Function::ExternalLinkage, "aevix_assert", module.get());
}

/**
 * Throws a runtime error to stop IR emission upon discovering a semantic fault.
 */
void CodeGenerator::error(const std::string& msg) {
    std::string formatted = "error: " + msg;
    if (current_line > 0) {
        formatted += "\n  --> " + current_file + ":" +
                     std::to_string(current_line) + ":" + std::to_string(current_col);
    }
    throw std::runtime_error(formatted);
}

void CodeGenerator::push_scope() {
    named_values.emplace_back();
    named_types.emplace_back();
    var_type_names_.emplace_back();
    ref_scopes_.emplace_back();
    scope_open_arrays_count.push_back(open_array_order.size());
}

void CodeGenerator::pop_scope() {
    named_values.pop_back();
    named_types.pop_back();
    var_type_names_.pop_back();
    ref_scopes_.pop_back();
    if (!scope_open_arrays_count.empty()) {
        auto target = scope_open_arrays_count.back();
        scope_open_arrays_count.pop_back();
        while (open_array_order.size() > target) {
            std::string name = open_array_order.back();
            open_array_order.pop_back();
            open_arrays.erase(name);
            open_epochs.erase(name);
            open_array_elem_types.erase(name);
        }
    }
}

void CodeGenerator::register_open_array(const std::string& name, llvm::Type* elem_ty) {
    open_arrays.insert(name);
    open_array_order.push_back(name);
    open_array_elem_types[name] = elem_ty;
}

bool CodeGenerator::is_open_array(const std::string& name) {
    return open_arrays.find(name) != open_arrays.end();
}

llvm::Type* CodeGenerator::open_array_elem_type(const std::string& name) {
    auto it = open_array_elem_types.find(name);
    if (it != open_array_elem_types.end()) return it->second;
    return builder->getInt32Ty();
}

// ============================================================================
// Slice Handling: open arrays (int[]) as a single { base*, i32 } value
// ============================================================================

llvm::StructType* CodeGenerator::slice_type_for(const std::string& base) {
    auto it = slice_types.find(base);
    if (it != slice_types.end()) return it->second;
    std::string sname = base + "Slice";
    if (base == "string[]") sname = "stringArraySlice";
    auto st = llvm::StructType::create(
        *context,
        {llvm::PointerType::getUnqual(*context), builder->getInt32Ty()},
        sname);
    slice_types[base] = st;
    slice_bases[st] = base;
    return st;
}

llvm::Type* CodeGenerator::slice_elem_type(llvm::StructType* st) {
    auto it = slice_bases.find(st);
    if (it == slice_bases.end()) return nullptr;
    if (it->second == "string[]") return slice_type_for("string");
    llvm::Type* e = scalar_type_for(it->second);
    if (e) return e;
    auto sit = struct_types.find(it->second);
    if (sit != struct_types.end()) return sit->second;
    return nullptr;
}

bool CodeGenerator::is_slice_ty(llvm::Type* ty) {
    if (!ty->isStructTy()) return false;
    return slice_bases.count(llvm::cast<llvm::StructType>(ty)) > 0;
}

llvm::Value* CodeGenerator::make_slice(llvm::Value* ptr, const std::string& base, llvm::Type* elem, llvm::Value* len) {
    llvm::StructType* st = slice_type_for(base);
    auto slice = builder->CreateInsertValue(llvm::UndefValue::get(st), ptr, 0, "slice");
    slice = builder->CreateInsertValue(slice, len, 1, "slice.len");
    return slice;
}

llvm::Value* CodeGenerator::make_string_slice(llvm::Value* ptr, llvm::Value* len) {
    llvm::StructType* st = slice_type_for("string");
    auto slice = builder->CreateInsertValue(llvm::UndefValue::get(st), ptr, 0, "str");
    slice = builder->CreateInsertValue(slice, len, 1, "str.len");
    return slice;
}

llvm::Value* CodeGenerator::make_string_array_slice(llvm::Value* ptr, llvm::Value* len) {
    llvm::StructType* st = slice_type_for("string[]");
    auto slice = builder->CreateInsertValue(llvm::UndefValue::get(st), ptr, 0, "sarr");
    slice = builder->CreateInsertValue(slice, len, 1, "sarr.len");
    return slice;
}

bool CodeGenerator::is_string_slice(llvm::Type* ty) {
    if (!ty || !ty->isStructTy()) return false;
    auto it = slice_bases.find(llvm::cast<llvm::StructType>(ty));
    return it != slice_bases.end() && it->second == "string";
}

llvm::Value* CodeGenerator::gen_string_concat(llvm::Value* left, llvm::Value* right) {
    auto lp = builder->CreateExtractValue(left, 0, "cat.lp");
    auto llen = builder->CreateExtractValue(left, 1, "cat.llen");
    auto rp = builder->CreateExtractValue(right, 0, "cat.rp");
    auto rlen = builder->CreateExtractValue(right, 1, "cat.rlen");

    auto total32 = builder->CreateAdd(llen, rlen, "cat.total");
    auto bytes32 = builder->CreateTrunc(builder->CreateZExt(total32, builder->getInt64Ty()), builder->getInt32Ty(), "cat.bytes");
    auto dst = builder->CreateCall(alloc_func, {bytes32}, "cat.ptr");
    emit_prefetch(dst);

    llvm::Function* memcpy_fn = llvm::Intrinsic::getOrInsertDeclaration(
        module.get(), llvm::Intrinsic::memcpy, llvm::Type::getVoidTy(*context),
        {llvm::PointerType::getUnqual(*context), llvm::PointerType::getUnqual(*context),
         builder->getInt64Ty(), builder->getInt1Ty()});
    builder->CreateCall(memcpy_fn, {dst, lp, builder->CreateZExt(llen, builder->getInt64Ty(), "cat.l64"), builder->getInt1(false)});
    auto dstr = builder->CreateInBoundsGEP(builder->getInt8Ty(), dst, llen, "cat.mid");
    builder->CreateCall(memcpy_fn, {dstr, rp, builder->CreateZExt(rlen, builder->getInt64Ty(), "cat.r64"), builder->getInt1(false)});

    return make_string_slice(dst, total32);
}

void CodeGenerator::define_var(const std::string& name, llvm::Value* alloc, llvm::Type* ty) {
    define_var(name, alloc, ty, "");
}

void CodeGenerator::define_var(const std::string& name, llvm::Value* alloc, llvm::Type* ty, const std::string& type_name) {
    named_values.back()[name] = alloc;
    named_types.back()[name] = ty;
    var_type_names_.back()[name] = type_name;
}

// Semantic type name of a variable ("" when unknown). Scans scopes outermost-in.
std::string CodeGenerator::lookup_var_type_name(const std::string& name) {
    for (auto it = var_type_names_.rbegin(); it != var_type_names_.rend(); ++it) {
        auto vit = it->find(name);
        if (vit != it->end()) return vit->second;
    }
    return "";
}

llvm::Value* CodeGenerator::lookup_var(const std::string& name, llvm::Type*& ty) {
    std::size_t idx = 0;
    return lookup_var_indexed(name, ty, idx);
}

llvm::Value* CodeGenerator::lookup_var_indexed(const std::string& name, llvm::Type*& ty, std::size_t& idx) {
    for (auto it = named_values.rbegin(); it != named_values.rend(); ++it) {
        auto vit = it->find(name);
        if (vit != it->end()) {
            idx = named_values.size() - 1 - std::distance(named_values.rbegin(), it);
            ty = named_types[idx][name];
            return vit->second;
        }
    }
    return nullptr;
}

bool CodeGenerator::is_ref_var(const std::string& name) {
    std::size_t idx = 0;
    llvm::Type* ty = nullptr;
    if (!lookup_var_indexed(name, ty, idx)) return false;
    return ref_scopes_[idx].count(name) > 0;
}

/**
 * Parses an Aevix type string (e.g., "int[5]") into base type and array size.
 * Accepts the primitive types plus every fixed-width type and registered
 * struct / enum names (enums are i32 values, so they parse like scalars).
 */
bool CodeGenerator::parse_type(const std::string& tn, std::string& base, int& arr_size) {
    base = tn;
    arr_size = -1;
    std::size_t br = tn.find('[');
    if (br != std::string::npos) {
        base = tn.substr(0, br);
        std::size_t close = tn.find(']', br);
        std::string sz = tn.substr(br + 1, close - br - 1);
        arr_size = sz.empty() ? 0 : std::stoi(sz);
    }
    if (is_numeric_type_name(base) || base == "bool" || base == "string") return true;
    if (struct_types.find(base) != struct_types.end()) return true;
    if (enum_names_.find(base) != enum_names_.end()) return true;
    return false;
}

llvm::Type* CodeGenerator::scalar_type_for(const std::string& base) {
    if (base == "int" || base == "i32") return builder->getInt32Ty();
    if (base == "i8" || base == "u8") return builder->getInt8Ty();
    if (base == "i16" || base == "u16") return builder->getInt16Ty();
    if (base == "i64" || base == "u64") return builder->getInt64Ty();
    if (base == "u32") return builder->getInt32Ty();
    if (base == "float" || base == "f64") return builder->getDoubleTy();
    if (base == "f32") return builder->getFloatTy();
    if (base == "bool") return builder->getInt1Ty();
    if (base == "string") return builder->getInt8Ty(); // legacy; string is normally a slice
    if (auto tagged = payload_layouts_.find(base); tagged != payload_layouts_.end()) return tagged->second.ir;
    if (enum_names_.find(base) != enum_names_.end()) return builder->getInt32Ty();
    return nullptr;
}

// ---------------------------------------------------------------------------
// Type-name classification (mirrors the sema rules in sema/sema.cpp)
// ---------------------------------------------------------------------------

// Base type of a (possibly array/slice) type string.
static std::string base_type_of(const std::string& tn) {
    std::size_t br = tn.find('[');
    return br == std::string::npos ? tn : tn.substr(0, br);
}

bool CodeGenerator::is_int_type_name(const std::string& tn) {
    const std::string b = base_type_of(tn);
    return b == "int" || b == "i8" || b == "i16" || b == "i32" || b == "i64"
        || b == "u8" || b == "u16" || b == "u32" || b == "u64";
}

bool CodeGenerator::is_float_type_name(const std::string& tn) {
    const std::string b = base_type_of(tn);
    return b == "float" || b == "f32" || b == "f64";
}

bool CodeGenerator::is_numeric_type_name(const std::string& tn) {
    return is_int_type_name(tn) || is_float_type_name(tn);
}

int CodeGenerator::type_width_bits(const std::string& tn) {
    const std::string b = base_type_of(tn);
    if (b == "i16" || b == "u16") return 16;
    if (b == "i32" || b == "u32" || b == "int") return 32;
    if (b == "i64" || b == "u64") return 64;
    if (b == "i8" || b == "u8") return 8;
    return -1;
}

int CodeGenerator::float_width_bits(const std::string& tn) {
    return base_type_of(tn) == "f32" ? 32 : 64; // float/f64
}

bool CodeGenerator::type_is_unsigned(const std::string& tn) {
    const std::string b = base_type_of(tn);
    return b == "u8" || b == "u16" || b == "u32" || b == "u64";
}

// Implicit coercions are widening-only: same type, int to a wider int, int to
// any float, or float to a wider float. Narrowing and every non-numeric
// cross-type assignment require an explicit to_* / sema check.
bool CodeGenerator::can_implicit_coerce(const std::string& src, const std::string& dest) {
    if (src == dest) return true;
    if ((src == "int" && dest == "i32") || (src == "i32" && dest == "int")) return true;
    if (!is_numeric_type_name(src) || !is_numeric_type_name(dest)) return false;
    if (is_int_type_name(src) && is_int_type_name(dest))
        return type_width_bits(dest) > type_width_bits(src);
    if (is_int_type_name(src) && is_float_type_name(dest)) return true;
    if (is_float_type_name(src) && is_float_type_name(dest))
        return float_width_bits(dest) >= float_width_bits(src);
    return false; // float -> int is narrowing and requires an explicit to_*
}

llvm::Type* CodeGenerator::llvm_type_for(const std::string& tn) {
    return llvm_type_from_name(tn);
}

llvm::Type* CodeGenerator::signature_type_for(const std::string& tn, const std::string& ctx) {
    if (tn.empty()) return nullptr;
    std::string base;
    int arr_size = -1;
    if (!parse_type(tn, base, arr_size)) {
        error("Unknown type '" + tn + "' in " + ctx);
    }
    if (struct_types.find(base) != struct_types.end()) {
        if (arr_size > 0) return llvm::ArrayType::get(struct_types[base], arr_size);
        return struct_types[base];
    }
    if (base == "string") {
        // string = a slice of i8; string[N] = fixed arrays of those slices;
        // string[] = a slice whose elements are string slices (one layer of
        // indirection deeper than i8).
        if (arr_size > 0) return llvm::ArrayType::get(slice_type_for("string"), arr_size);
        if (arr_size == 0) return slice_type_for("string[]");
        return slice_type_for("string");
    }
    llvm::Type* b = scalar_type_for(base);
    if (arr_size >= 0) {
        if (arr_size == 0) {
            // Open array (int[]) in signature context: a slice { base*, i32 }
            return slice_type_for(base);
        }
        return llvm::ArrayType::get(b, arr_size);
    }
    return b;
}

bool CodeGenerator::is_struct(const std::string& tn) {
    return struct_types.find(tn) != struct_types.end();
}

llvm::StructType* CodeGenerator::struct_type_for(const std::string& tn) {
    auto it = struct_types.find(tn);
    if (it != struct_types.end()) return it->second;
    return nullptr;
}

int CodeGenerator::struct_field_index(const std::string& st, const std::string& field) {
    auto it = struct_field_indices.find(st);
    if (it == struct_field_indices.end()) return -1;
    auto fit = it->second.find(field);
    if (fit == it->second.end()) return -1;
    return fit->second;
}

llvm::Type* CodeGenerator::struct_field_type(const std::string& st, const std::string& field) {
    int idx = struct_field_index(st, field);
    if (idx < 0) return nullptr;
    return struct_type_for(st)->getElementType(idx);
}

void CodeGenerator::register_struct(const StructDecl& sd) {
    if (struct_types.find(sd.name) != struct_types.end()) return;
    struct_decls[sd.name] = &sd;
    std::vector<llvm::Type*> field_types;
    for (const auto& f : sd.fields) {
        std::string fb;
        int fsz = -1;
        parse_type(f.var_type, fb, fsz);
        field_types.push_back(llvm_type_from_name(f.var_type));
    }
    auto st = llvm::StructType::create(*context, field_types, sd.name);
    struct_types[sd.name] = st;
    std::map<std::string, int> idx_map;
    std::map<std::string, std::string> fname_map;
    for (std::size_t i = 0; i < sd.fields.size(); ++i) {
        idx_map[sd.fields[i].name] = (int)i;
        fname_map[sd.fields[i].name] = sd.fields[i].var_type;
    }
    struct_field_indices[sd.name] = idx_map;
    field_type_names_[sd.name] = fname_map;
}

void CodeGenerator::register_enum(const EnumDecl& ed) {
    if (enum_names_.find(ed.name) != enum_names_.end()) return;
    enum_names_.insert(ed.name);
    enum_variants_[ed.name] = ed.variants;
    if (std::any_of(ed.payload_types.begin(), ed.payload_types.end(), [](const auto& t) { return !t.empty(); })) {
        PayloadLayout layout;
        layout.types = ed.payload_types;
        std::vector<llvm::Type*> fields{builder->getInt32Ty()};
        for (const auto& type : layout.types) {
            layout.slots.push_back(type.empty() ? 0u : static_cast<unsigned>(fields.size()));
            if (!type.empty()) {
                const auto base = base_type_of(type);
                const bool primitive = is_numeric_type_name(base) || base == "bool" || base == "string";
                const bool primitive_shape = type == base || type == base + "[]";
                const bool unit_enum = type != ed.name && is_enum(type) && !payload_layouts_.count(type);
                if (!(primitive && primitive_shape) && !unit_enum && !plain_payload_records_.count(type))
                    error("Unsupported enum payload type " + type);
                auto* ir = llvm_type_from_name(type);
                fields.push_back(ir);
            }
        }
        layout.ir = llvm::StructType::create(*context, fields, ed.name);
        payload_layouts_.emplace(ed.name, std::move(layout));
    }
    for (std::size_t i = 0; i < ed.variants.size(); ++i) {
        enum_variant_indices_[ed.name + "." + ed.variants[i]] = (int)i;
    }
}

bool CodeGenerator::is_enum(const std::string& name) {
    return enum_names_.find(name) != enum_names_.end();
}

bool CodeGenerator::is_enum_variant(const std::string& en, const std::string& variant) {
    auto it = enum_variants_.find(en);
    if (it == enum_variants_.end()) return false;
    for (const auto& v : it->second) if (v == variant) return true;
    return false;
}

int CodeGenerator::enum_variant_index(const std::string& en, const std::string& variant) {
    auto it = enum_variant_indices_.find(en + "." + variant);
    return it == enum_variant_indices_.end() ? -1 : it->second;
}

bool CodeGenerator::is_enum_variant_expr(const std::shared_ptr<Expr>& e) {
    auto ma = std::dynamic_pointer_cast<MemberAccess>(e);
    if (!ma) return false;
    auto v = std::dynamic_pointer_cast<Variable>(ma->object);
    if (!v || !is_enum(v->name)) return false;
    return is_enum_variant(v->name, ma->member);
}

// Helper to convert an Aevix type string (scalar/array/struct) to an LLVM type.
llvm::Type* CodeGenerator::llvm_type_from_name(const std::string& tn) {
    std::string base;
    int arr_size = -1;
    parse_type(tn, base, arr_size);
    if (base == "string") {
        // string = a slice of i8; string[N] = fixed arrays of those slices;
        // string[] = a slice whose elements are string slices.
        if (arr_size > 0) return llvm::ArrayType::get(slice_type_for("string"), arr_size);
        if (arr_size == 0) return slice_type_for("string[]");
        return slice_type_for("string");
    }
    if (arr_size == 0) {
        // open array (int[]) maps to a slice struct { base*, i32 }
        return slice_type_for(base);
    }
    if (arr_size > 0) {
        llvm::Type* sc = scalar_type_for(base);
        if (sc) return llvm::ArrayType::get(sc, arr_size);
    }
    llvm::Type* sc = scalar_type_for(base);
    if (sc) return sc;
    auto sit = struct_types.find(base);
    if (sit != struct_types.end()) return sit->second;
    return llvm::Type::getVoidTy(*context);
}

llvm::Value* CodeGenerator::build_struct_literal(const StructLiteral& sl) {
    auto it = struct_types.find(sl.name);
    if (it == struct_types.end()) error("Unknown struct: " + sl.name);
    llvm::StructType* st = it->second;
    auto alloc = create_alloca(st, nullptr, sl.name + ".lit");
    std::size_t n = st->getNumElements();
    if (sl.args.size() != n) error("Struct '" + sl.name + "' expects " + std::to_string(n) + " fields, got " + std::to_string(sl.args.size()));

    // Field index -> argument index. Sema rejects unknown, duplicate and
    // missing names before codegen runs; the guard in the store loop keeps a
    // literal that arrives without that check from indexing past args.
    std::vector<std::size_t> order(n, n);
    std::size_t named = 0;
    for (const auto& fn : sl.field_names)
        if (!fn.empty()) ++named;
    if (named == 0) {
        for (std::size_t j = 0; j < n; ++j) order[j] = j;
    } else {
        auto decl = struct_decls.find(sl.name);
        if (decl == struct_decls.end()) error("Unknown struct: " + sl.name);
        const auto& fields = decl->second->fields;
        for (std::size_t i = 0; i < n; ++i) {
            for (std::size_t j = 0; j < fields.size(); ++j) {
                if (fields[j].name == sl.field_names[i]) {
                    order[j] = i;
                    break;
                }
            }
        }
    }

    for (std::size_t j = 0; j < n; ++j) {
        // Sema rejects unknown, duplicate and missing names; this guard keeps a
        // literal that reaches codegen without sema from indexing past args.
        if (order[j] >= n) error("Struct '" + sl.name + "' is missing a value for field " + std::to_string(j));
        llvm::Value* v = generate_expr(sl.args[order[j]]);
        if (!v) return nullptr;
        llvm::Type* fty = st->getElementType(j);
        if (fty->isDoubleTy() && v->getType()->isIntegerTy(32)) {
            v = builder->CreateSIToFP(v, builder->getDoubleTy(), "cast");
        } else if (is_slice_ty(fty)) {
            v = coerce_to_slice(v, llvm::cast<llvm::StructType>(fty),
                "Type mismatch for field " + std::to_string(j) + " of struct '" + sl.name + "'");
        } else if (fty != v->getType()) {
            error("Type mismatch for field " + std::to_string(j) + " of struct '" + sl.name + "'");
        }
        llvm::Value* fptr = builder->CreateInBoundsGEP(st, alloc, {builder->getInt32(0), builder->getInt32((int)j)}, "f");
        builder->CreateStore(v, fptr);
    }
    return builder->CreateLoad(st, alloc, sl.name + ".val");
}

// Get pointer to a struct field (for read or write). Returns the field's type.
llvm::Value* CodeGenerator::gen_member_ptr(const MemberAccess& ma) {
    llvm::Type* fty = nullptr;
    return gen_member_ptr_inner(ma, fty);
}

llvm::Value* CodeGenerator::gen_member_ptr_inner(const MemberAccess& ma, llvm::Type*& field_ty) {
    llvm::Type* st_ty = nullptr;
    llvm::Value* base = nullptr;

    if (auto var = std::dynamic_pointer_cast<Variable>(ma.object)) {
        base = lookup_var(var->name, st_ty);
        if (!base) error("Variable not found: " + var->name);
        if (is_ref_var(var->name)) {
            base = builder->CreateLoad(builder->getPtrTy(), base, var->name + ".ref");
        }
        if (!st_ty->isStructTy()) error("'." + ma.member + "' on a non-struct value");
    } else if (auto inner = std::dynamic_pointer_cast<MemberAccess>(ma.object)) {
        llvm::Type* inner_ty = nullptr;
        base = gen_member_ptr_inner(*inner, inner_ty);
        st_ty = inner_ty;
        if (!st_ty->isStructTy()) error("'." + ma.member + "' on a non-struct value");
    } else if (auto ix = std::dynamic_pointer_cast<Index>(ma.object)) {
        llvm::Type* elem_ty = nullptr;
        base = gen_index_ptr(*ix, elem_ty);
        st_ty = elem_ty;
        if (!st_ty->isStructTy()) error("'." + ma.member + "' on a non-struct value");
    } else {
        error("Invalid member access target");
    }

    int idx = struct_field_index(st_ty->getStructName().str(), ma.member);
    if (idx < 0) error("Struct '" + st_ty->getStructName().str() + "' has no field '" + ma.member + "'");
    field_ty = llvm::cast<llvm::StructType>(st_ty)->getElementType(idx);
    return builder->CreateInBoundsGEP(st_ty, base, {builder->getInt32(0), builder->getInt32(idx)}, "field");
}

bool CodeGenerator::is_numeric(llvm::Type* ty) {
    if (ty->isIntegerTy() && !ty->isIntegerTy(1)) return true; // all int widths
    return ty->isFloatTy() || ty->isDoubleTy();
}

void CodeGenerator::promote_binop_operands(llvm::Value*& left, llvm::Value*& right) {
    if (left->getType()->isIntegerTy(8)) left = builder->CreateZExt(left, builder->getInt32Ty(), "char.up");
    if (right->getType()->isIntegerTy(8)) right = builder->CreateZExt(right, builder->getInt32Ty(), "char.up");
    if (left->getType()->isIntegerTy(32) && right->getType()->isDoubleTy())
        left = builder->CreateSIToFP(left, builder->getDoubleTy(), "tofloat");
    else if (right->getType()->isIntegerTy(32) && left->getType()->isDoubleTy())
        right = builder->CreateSIToFP(right, builder->getDoubleTy(), "tofloat");
}

void CodeGenerator::promote_binop_operands(llvm::Value*& left, llvm::Value*& right,
                                           const std::string& lname, const std::string& rname) {
    std::string target = common_numeric_name(lname, rname);
    if (target.empty()) {
        // Fallback: fall back to old LLVM-based promotion for values whose
        // type names are unknown (e.g. nested expressions, cached temporaries).
        if (left->getType()->isIntegerTy(8)) left = builder->CreateZExt(left, builder->getInt32Ty(), "char.up");
        if (right->getType()->isIntegerTy(8)) right = builder->CreateZExt(right, builder->getInt32Ty(), "char.up");
        // Mixed-signedness compare/arith with a bare int literal: the small
        // operand must be widened to i32 before the (signed) instruction.
        if (left->getType()->isIntegerTy(16) && right->getType()->isIntegerTy(32))
            left = type_is_unsigned(lname) ? builder->CreateZExt(left, builder->getInt32Ty(), "u16.up")
                                           : builder->CreateSExt(left, builder->getInt32Ty(), "i16.up");
        else if (right->getType()->isIntegerTy(16) && left->getType()->isIntegerTy(32))
            right = type_is_unsigned(rname) ? builder->CreateZExt(right, builder->getInt32Ty(), "u16.up")
                                            : builder->CreateSExt(right, builder->getInt32Ty(), "i16.up");
        if (left->getType()->isIntegerTy(32) && right->getType()->isDoubleTy())
            left = builder->CreateSIToFP(left, builder->getDoubleTy(), "tofloat");
        else if (right->getType()->isIntegerTy(32) && left->getType()->isDoubleTy())
            right = builder->CreateSIToFP(right, builder->getDoubleTy(), "tofloat");
        return;
    }
    left  = coerce_numeric(left,  lname, target);
    right = coerce_numeric(right, rname, target);
}

void CodeGenerator::require_numeric(llvm::Value* v, const std::string& ctx) {
    if (!is_numeric(v->getType())) {
        error("Operator " + ctx + " requires numeric operands");
    }
}

void CodeGenerator::require_bool(llvm::Value* v, const std::string& ctx) {
    require_bool_type(v->getType(), ctx);
}

void CodeGenerator::require_bool_type(llvm::Type* ty, const std::string& ctx) {
    if (!ty->isIntegerTy(1)) {
        error(ctx + " requires a bool condition");
    }
}

std::string CodeGenerator::llvm_type_name(llvm::Type* ty) {
    if (ty->isIntegerTy(8)) return "string char";
    if (ty->isIntegerTy(16)) return "i16";
    if (ty->isIntegerTy(32)) return "int";
    if (ty->isIntegerTy(64)) return "i64";
    if (ty->isFloatTy()) return "f32";
    if (ty->isDoubleTy()) return "float";
    if (ty->isIntegerTy(1)) return "bool";
    if (is_string_slice(ty)) return "string";
    if (ty->isPointerTy()) return "string";
    if (ty->isArrayTy()) return "array";
    if (ty->isStructTy()) return ty->getStructName().str();
    return "unknown";
}

// ============================================================================
// Enum values are represented as i32 indices, computed as the declaration
// order in the enum type.
// ============================================================================

// Canonical function type name: declared Aevix type strings are already
// canonical ("i64", "Color", "i64[]", ...), so this is the identity.
std::string CodeGenerator::fn_type_name(const std::string& tn) {
    return tn;
}

bool CodeGenerator::is_slice_dest(const std::string& tn) {
    if (tn.empty()) return false;
    if (tn.find("[]") != std::string::npos) return true;
    // A plain "string" destination is an i8 slice; a fixed "string[3]" is a
    // real array of strings and must NOT be treated as a slice destination.
    return tn == "string";
}

std::string CodeGenerator::lltype_to_name(llvm::Type* ty) {
    if (ty->isIntegerTy(1)) return "bool";
    if (ty->isIntegerTy(8)) return "i8";
    if (ty->isIntegerTy(16)) return "i16";
    if (ty->isIntegerTy(32)) return "int";
    if (ty->isIntegerTy(64)) return "i64";
    if (ty->isFloatTy()) return "f32";
    if (ty->isDoubleTy()) return "float";
    if (is_string_slice(ty)) return "string";
    if (is_slice_ty(ty)) {
        auto it = slice_bases.find(llvm::cast<llvm::StructType>(ty));
        if (it != slice_bases.end()) return it->second + "[]";
        return "unknown[]";
    }
    if (ty->isPointerTy()) return "string";
    if (ty->isArrayTy()) {
        auto at = llvm::cast<llvm::ArrayType>(ty);
        return lltype_to_name(at->getElementType()) + "[" +
               std::to_string(at->getNumElements()) + "]";
    }
    if (ty->isStructTy()) return ty->getStructName().str();
    return "unknown";
}

// Mirrors sema's common_numeric (sema/sema.cpp:69): the result type of an
// arithmetic op, or "" when the operand kinds clash (mixed signedness).
std::string CodeGenerator::common_numeric_name(const std::string& a, const std::string& b) {
    if (a == b) return a;
    if (is_float_type_name(a)) return is_float_type_name(b) ? (float_width_bits(a) >= float_width_bits(b) ? a : b) : a;
    if (is_float_type_name(b)) return b;
    if (is_int_type_name(a) && is_int_type_name(b)) {
        if (type_is_unsigned(a) != type_is_unsigned(b)) return ""; // mixed signedness
        return type_width_bits(a) >= type_width_bits(b) ? a : b;
    }
    return "";
}

// Element type name reached by indexing a value whose type name is `tn`.
// A bare "string" (a slice of i8) yields raw i8; an array/slice *of* strings
// yields "string" (the element is itself a slice).
static std::string index_elem_type_name(const std::string& tn) {
    if (tn.empty()) return "";
    bool has_bracket = tn.find('[') != std::string::npos;
    std::string el = base_type_of(tn);
    if (!has_bracket && el == "string") return "i8";
    return el;
}

std::string CodeGenerator::expr_type_name(const std::shared_ptr<Expr>& e) {
    if (!e) return "";
    if (auto n = std::dynamic_pointer_cast<Number>(e)) return "int";
    if (auto f = std::dynamic_pointer_cast<Float>(e)) return "float";
    if (auto b = std::dynamic_pointer_cast<Bool>(e)) return "bool";
    if (auto s = std::dynamic_pointer_cast<String>(e)) return "string";
    if (auto var = std::dynamic_pointer_cast<Variable>(e)) {
        std::string tn = lookup_var_type_name(var->name);
        if (!tn.empty()) return tn;
        if (is_open_array(var->name)) {
            auto oit = open_array_elem_type_names.find(var->name);
            if (oit != open_array_elem_type_names.end()) return base_type_of(oit->second) + "[]";
        }
        llvm::Type* ty = nullptr;
        if (lookup_var(var->name, ty)) return lltype_to_name(ty);
        return "";
    }
    if (auto al = std::dynamic_pointer_cast<ArrayLit>(e)) {
        if (al->elements.empty()) return "";
        std::string el = expr_type_name(al->elements[0]);
        if (el.empty()) return "";
        return el + "[" + std::to_string(al->elements.size()) + "]";
    }
    if (auto ix = std::dynamic_pointer_cast<Index>(e)) {
        return index_elem_type_name(expr_type_name(ix->object));
    }
    if (auto ma = std::dynamic_pointer_cast<MemberAccess>(e)) {
        if (is_enum_variant_expr(e)) {
            // Color.red: the object is the enum *name*, not an existing
            // variable, so report the enum type name directly.
            if (auto vobj = std::dynamic_pointer_cast<Variable>(ma->object))
                if (is_enum(vobj->name)) return vobj->name;
            return expr_type_name(ma->object);
        }
        std::string on = expr_type_name(ma->object);
        auto it = field_type_names_.find(base_type_of(on));
        if (it != field_type_names_.end()) {
            auto fit = it->second.find(ma->member);
            if (fit != it->second.end()) return fit->second;
        }
        return "";
    }
    if (auto sl = std::dynamic_pointer_cast<StructLiteral>(e)) return sl->name;
    if (auto n = std::dynamic_pointer_cast<New>(e)) return n->base + "[]";
    if (auto call = std::dynamic_pointer_cast<Call>(e)) {
        const auto period = call->callee.rfind('.');
        if (period != std::string::npos) {
            auto owner = call->callee.substr(0, period);
            if (payload_layouts_.count(owner)) return owner;
        }
        auto it = return_type_names_.find(call->callee);
        if (it != return_type_names_.end()) return it->second;
        if (const auto fixed = aevix::fixed_conversion_target(call->callee); !fixed.empty())
            return std::string(fixed);
        static const std::map<std::string, std::string> builtin_returns = {
            {"time_monotonic_ns", "i64"}, {"time_sleep_ns", "int"},
            {"task_pair_i64", "int"},
            {"task_pool_open", "int"}, {"task_submit_i64", "int"}, {"task_cancel", "int"}, {"task_take_i64", "int"}, {"task_pool_close", "int"},
            {"len", "int"}, {"argc", "int"}, {"arg", "string"}, {"read", "string"},
            {"arena_epoch_id", "i64"},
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
            {"input", "string"}, {"trim", "string"}, {"contains", "bool"},
            {"startswith", "bool"}, {"endswith", "bool"}, {"char_at", "string"},
            {"byte_at", "int"}, {"string_from_bytes", "string"}, {"str_hash", "int"}, {"join", "string"}, {"rand", "int"},
            {"sqrt", "float"}, {"sin", "float"}, {"cos", "float"}, {"tan", "float"},
            {"log", "float"}, {"exp", "float"}, {"floor", "float"}, {"ceil", "float"},
            {"to_str", "string"}, {"to_int", "int"}, {"to_float", "float"},
            {"substr", "string"}, {"split", "string[]"},
        };
        auto bit = builtin_returns.find(call->callee);
        if (bit != builtin_returns.end()) return bit->second;
        return "";
    }
    if (auto neg = std::dynamic_pointer_cast<Neg>(e)) return expr_type_name(neg->value);
    if (auto add = std::dynamic_pointer_cast<Add>(e)) {
        std::string lt = expr_type_name(add->left), rt = expr_type_name(add->right);
        if (lt == "string" && rt == "string") return "string";
        return common_numeric_name(lt, rt);
    }
    if (auto sub = std::dynamic_pointer_cast<Sub>(e)) return common_numeric_name(expr_type_name(sub->left), expr_type_name(sub->right));
    if (auto mul = std::dynamic_pointer_cast<Mul>(e)) return common_numeric_name(expr_type_name(mul->left), expr_type_name(mul->right));
    if (auto div = std::dynamic_pointer_cast<Div>(e)) return common_numeric_name(expr_type_name(div->left), expr_type_name(div->right));
    if (std::dynamic_pointer_cast<CmpOp>(e)) return "bool";
    if (std::dynamic_pointer_cast<And>(e)) return "bool";
    if (std::dynamic_pointer_cast<Or>(e)) return "bool";
    if (std::dynamic_pointer_cast<Not>(e)) return "bool";
    if (auto prop = std::dynamic_pointer_cast<Propagate>(e)) {
        const auto nominal = expr_type_name(prop->operand);
        const auto layout = payload_layouts_.find(nominal);
        if (layout != payload_layouts_.end() && aevix_builtin_sum::is_kind(nominal, "Result"))
            return layout->second.types.at(0);
        return "";
    }
    if (auto mx = std::dynamic_pointer_cast<MatchExpr>(e)) {
        if (!mx->cases.empty()) {
            const auto nominal = expr_type_name(mx->scrutinee);
            if (auto found = payload_layouts_.find(nominal); found != payload_layouts_.end()) {
                auto [tag, binding] = payload_pattern(nominal, mx->cases[0].value);
                var_type_names_.emplace_back();
                if (!binding.empty() && binding != "_")
                    var_type_names_.back()[binding] = found->second.types[tag];
                auto type = expr_type_name(mx->cases[0].body);
                var_type_names_.pop_back();
                return type;
            }
            return expr_type_name(mx->cases[0].body);
        }
        if (mx->default_body) return expr_type_name(mx->default_body);
    }
    return "";
}

// Emits a numeric conversion between two scalar type names (validated by sema).
llvm::Value* CodeGenerator::coerce_numeric(llvm::Value* v, const std::string& src, const std::string& dest) {
    if (src == dest || !v) return v;
    if (!is_numeric_type_name(src) || !is_numeric_type_name(dest)) {
        if (v->getType() != llvm_type_from_name(dest)) {
            error("Cannot convert " + src + " to " + dest);
        }
        return v;
    }
    bool src_int = is_int_type_name(src);
    bool dst_int = is_int_type_name(dest);
    bool src_float = is_float_type_name(src);
    bool dst_float = is_float_type_name(dest);

    if (src_int && dst_int) {
        int sw = type_width_bits(src), dw = type_width_bits(dest);
        if (dw > sw) {
            return type_is_unsigned(src) || type_is_unsigned(dest)
                ? builder->CreateZExt(v, llvm_type_from_name(dest), "zext")
                : builder->CreateSExt(v, llvm_type_from_name(dest), "sext");
        }
        if (dw < sw) return builder->CreateTrunc(v, llvm_type_from_name(dest), "trunc");
        return v; // same width (int vs i32/u32, i8 vs u8)
    }
    if (src_int && dst_float) {
        return type_is_unsigned(src)
            ? builder->CreateUIToFP(v, llvm_type_from_name(dest), "uitofp")
            : builder->CreateSIToFP(v, llvm_type_from_name(dest), "sitofp");
    }
    if (src_float && dst_int) {
        return type_is_unsigned(dest)
            ? builder->CreateFPToUI(v, llvm_type_from_name(dest), "fptoui")
            : builder->CreateFPToSI(v, llvm_type_from_name(dest), "fptosi");
    }
    if (src_float && dst_float) {
        int sw = float_width_bits(src), dw = float_width_bits(dest);
        if (dw > sw) return builder->CreateFPExt(v, llvm_type_from_name(dest), "fpext");
        if (dw < sw) return builder->CreateFPTrunc(v, llvm_type_from_name(dest), "fptrunc");
        return v;
    }
    error("Cannot convert " + src + " to " + dest);
}

// Builds a slice of `base` elements in the arena from an array literal,
// coercing each element to the base type. `base` is the *element* type name
// ("int", "i64", "Color", "string", ...).
llvm::Value* CodeGenerator::make_slice_from_lit(const ArrayLit& al, const std::string& base) {
    llvm::Type* elem = (base == "string")
        ? static_cast<llvm::Type*>(slice_type_for("string"))
        : scalar_type_for(base);
    // A struct element is as valid as a scalar one; only an unknown name is an error.
    if (!elem) {
        auto sit = struct_types.find(base);
        if (sit != struct_types.end()) elem = sit->second;
    }
    if (!elem) error("Unknown element type in array literal: " + base);
    // A slice *of strings* is wrapped by string[]Slice, not the string slice.
    const std::string wrap = (base == "string") ? "string[]" : base;
    if (al.elements.empty()) {
        llvm::Value* nullp = llvm::ConstantPointerNull::get(llvm::PointerType::getUnqual(*context));
        return make_slice(nullp, wrap, elem, builder->getInt32(0));
    }
    uint64_t elem_bytes = module->getDataLayout().getTypeAllocSize(elem);
    llvm::Value* bytes64 = llvm::ConstantInt::get(builder->getInt64Ty(), elem_bytes * al.elements.size());
    llvm::Value* bytes32 = builder->CreateTrunc(bytes64, builder->getInt32Ty(), "bytes");
    llvm::Value* ptr = builder->CreateCall(alloc_func, {bytes32}, "lit.ptr");
    emit_prefetch(ptr);
    for (std::size_t i = 0; i < al.elements.size(); ++i) {
        const std::string en = expr_type_name(al.elements[i]);
        if (!en.empty() && en != base && !can_implicit_coerce(en, base))
            error("Array literal must contain a single type (got " + en + " and " + base + ")");
        llvm::Value* ev = coerce_expr_to(al.elements[i], base);
        if (!ev) return nullptr;
        llvm::Value* ep = builder->CreateInBoundsGEP(elem, ptr, {builder->getInt32((int)i)}, "lit.elem");
        builder->CreateStore(ev, ep);
    }
    return make_slice(ptr, wrap, elem, builder->getInt32((int)al.elements.size()));
}

// Coerces an expression to a named target type. Dest may be a slice ("int[]",
// "string"), a fixed array ("int[3]"), a scalar ("i64", "f32", "Color"), or
// an enum name. Array literals are rebuilt with per-element coercion and
// integer literals are materialized at the target width.
llvm::Value* CodeGenerator::coerce_expr_to(const std::shared_ptr<Expr>& e, const std::string& dest) {
    if (!e) return nullptr;
    std::string db = base_type_of(dest);
    int darr = -1;
    {
        std::string dbg;
        parse_type(dest, dbg, darr);
    }

    if (is_slice_dest(dest)) {
        if (auto al = std::dynamic_pointer_cast<ArrayLit>(e)) {
            // For "string[]" the element base is "string"; for "Color[]" it is
            // "Color". base_type_of already peeled the brackets.
            return make_slice_from_lit(*al, db == "string" ? "string" : db);
        }
        llvm::Value* v = generate_expr(e);
        if (!v) return nullptr;
        if (is_slice_ty(v->getType())) return v; // already a slice; sema checked it
        if (v->getType()->isArrayTy()) return copy_array_to_slice(v, slice_type_for(db == "string" ? "string[]" : db));
        return v;
    }

    if (darr > 0) {
        llvm::Type* elem_ty = nullptr;
        if (db == "string") {
            elem_ty = static_cast<llvm::Type*>(slice_type_for("string"));
        } else if (llvm::Type* st = scalar_type_for(db)) {
            elem_ty = st;
        } else {
            auto sit = struct_types.find(db);
            if (sit != struct_types.end()) elem_ty = sit->second;
        }
        if (!elem_ty) error("Unknown array type: " + dest);
        llvm::Type* arr_ty = llvm::ArrayType::get(elem_ty, darr);
        if (auto al = std::dynamic_pointer_cast<ArrayLit>(e)) {
            if (al->elements.size() != (std::size_t)darr) error("Array literal size mismatch");
            llvm::Value* tmp = create_alloca(arr_ty, nullptr, "arr.coerce");
            for (int i = 0; i < darr; ++i) {
                const std::string en = expr_type_name(al->elements[i]);
                if (!en.empty() && en != db && !can_implicit_coerce(en, db))
                    error("Element type mismatch: cannot convert " + en + " to " + db
                          + " in array literal of " + dest);
                llvm::Value* ev = coerce_expr_to(al->elements[i], db);
                if (!ev) return nullptr;
                llvm::Value* ep = builder->CreateInBoundsGEP(arr_ty, tmp, {builder->getInt32(0), builder->getInt32(i)}, "arr.elem");
                builder->CreateStore(ev, ep);
            }
            return builder->CreateLoad(arr_ty, tmp, "arr.val");
        }
        llvm::Value* v = generate_expr(e);
        if (!v) return nullptr;
        if (v->getType() != arr_ty) error("Cannot assign " + lltype_to_name(v->getType()) + " to " + dest);
        return v;
    }

    // Scalar / struct / enum destination.
    const std::string src = expr_type_name(e);
    if (src == dest) return generate_expr(e);

    if (auto n = std::dynamic_pointer_cast<Number>(e)) {
        if (is_int_type_name(dest)) {
            // The context has already selected the target width. Make its
            // modulo behavior explicit even when LLVM assertions are enabled.
            auto bits = llvm::APInt(64, n->value).zextOrTrunc(type_width_bits(dest));
            return llvm::ConstantInt::get(llvm_type_from_name(dest), bits);
        }
        if (is_float_type_name(dest)) {
            return llvm::ConstantFP::get(llvm_type_from_name(dest), (double)n->value);
        }
    }
    if (auto f = std::dynamic_pointer_cast<Float>(e)) {
        if (is_float_type_name(dest)) {
            return llvm::ConstantFP::get(llvm_type_from_name(dest), f->value);
        }
    }
    if (auto neg = std::dynamic_pointer_cast<Neg>(e)) {
        if (auto inner = std::dynamic_pointer_cast<Number>(neg->value)) {
            if (is_int_type_name(dest)) {
                auto w = llvm::APInt(64, inner->value).zextOrTrunc(type_width_bits(dest));
                w = -w;
                return llvm::ConstantInt::get(llvm_type_from_name(dest), w);
            }
        }
        if (auto finner = std::dynamic_pointer_cast<Float>(neg->value)) {
            if (is_float_type_name(dest)) {
                return llvm::ConstantFP::get(llvm_type_from_name(dest), -finner->value);
            }
        }
        llvm::Value* v = generate_expr(neg->value);
        if (!v) return nullptr;
        llvm::Value* negv = is_float_type_name(dest)
            ? builder->CreateFNeg(v, "negtmp")
            : builder->CreateNeg(v, "negtmp");
        return coerce_numeric(negv, src, dest);
    }

    llvm::Value* v = generate_expr(e);
    if (!v) return nullptr;
    std::string sname = src.empty() ? lltype_to_name(v->getType()) : src;
    if (sname == dest) return v;
    if (!can_implicit_coerce(sname, dest))
        error("Cannot convert " + sname + " to " + dest);
    return coerce_numeric(v, sname, dest);
}

// ============================================================================
// Array Handling
// ============================================================================

llvm::Value* CodeGenerator::gen_ref_arg_ptr(const std::shared_ptr<Expr>& e,
                                                 llvm::Type*& storage_type) {
    if (auto var = std::dynamic_pointer_cast<Variable>(e)) {
        llvm::Value* alloc = lookup_var(var->name, storage_type);
        if (!alloc) error("Cannot resolve lvalue: " + var->name);
        if (is_ref_var(var->name))
            return builder->CreateLoad(builder->getPtrTy(), alloc, var->name + ".ref");
        return alloc;
    }
    if (auto ix = std::dynamic_pointer_cast<Index>(e))
        return gen_index_ptr(*ix, storage_type);
    if (auto ma = std::dynamic_pointer_cast<MemberAccess>(e))
        return gen_member_ptr_inner(*ma, storage_type);
    error("Cannot pass a temporary value to a ref parameter");
    return nullptr;
}

llvm::Type* CodeGenerator::element_type_of(const std::shared_ptr<Expr>& e) {
    if (auto n = std::dynamic_pointer_cast<Number>(e)) return builder->getInt32Ty();
    if (auto f = std::dynamic_pointer_cast<Float>(e)) return builder->getDoubleTy();
    if (auto b = std::dynamic_pointer_cast<Bool>(e)) return builder->getInt1Ty();
    if (auto s = std::dynamic_pointer_cast<String>(e)) return slice_type_for("string");
    if (auto al = std::dynamic_pointer_cast<ArrayLit>(e)) return build_array_type(*al);
    if (auto sl = std::dynamic_pointer_cast<StructLiteral>(e)) {
        auto it = struct_types.find(sl->name);
        if (it == struct_types.end()) error("Unknown struct: " + sl->name);
        return it->second;
    }
    if (auto ma = std::dynamic_pointer_cast<MemberAccess>(e)) {
        llvm::Type* fty = nullptr;
        gen_member_ptr_inner(*ma, fty);
        return fty;
    }
    if (auto var = std::dynamic_pointer_cast<Variable>(e)) {
        llvm::Type* t = nullptr;
        llvm::Value* alloc = lookup_var(var->name, t);
        if (!alloc) error("Variable not found: " + var->name);
        if (is_open_array(var->name)) return open_array_elem_type(var->name);
        if (!t->isArrayTy()) error("Variable '" + var->name + "' is not an array");
        return t;
    }
    error("Array elements must be literals of a single type");
}

std::string CodeGenerator::array_elem_type_name(const ArrayLit& al) {
    if (al.elements.empty()) error("Cannot infer the element type of an empty array ([])");
    std::string acc = expr_type_name(al.elements[0]);
    if (acc.empty()) error("Cannot infer the element type of an array literal");
    for (std::size_t i = 1; i < al.elements.size(); ++i) {
        std::string other = expr_type_name(al.elements[i]);
        if (other.empty()) error("Cannot infer the element type of an array literal");
        if (acc == other) continue;
        // Unify only same-family aliases ("int"/"i32", "float"/"f64"). A mixed
        // int+float literal is rejected: numeric literals never silently widen
        // inside an unchecked (inferred) array literal.
        bool same_family = is_float_type_name(acc) == is_float_type_name(other);
        bool same_shape = !is_float_type_name(acc)
            ? (type_width_bits(acc) == type_width_bits(other)
               && type_is_unsigned(acc) == type_is_unsigned(other))
            : (float_width_bits(acc) == float_width_bits(other));
        if (is_numeric_type_name(acc) && is_numeric_type_name(other)
            && same_family && same_shape) {
            acc = common_numeric_name(acc, other);
            if (acc.empty()) error("Array elements have incompatible numeric types");
            continue;
        }
        error("Array elements must share a single type (got " + acc + " and " + other + ")");
    }
    return acc;
}

llvm::Type* CodeGenerator::build_array_type(const ArrayLit& al) {
    return llvm::ArrayType::get(llvm_type_from_name(array_elem_type_name(al)), al.elements.size());
}

llvm::Constant* CodeGenerator::build_array_constant(const ArrayLit& al) {
    llvm::Type* arr_ty = build_array_type(al);
    std::vector<llvm::Constant*> cels;
    cels.reserve(al.elements.size());
    for (const auto& e : al.elements) {
        if (auto n = std::dynamic_pointer_cast<Number>(e)) cels.push_back(builder->getInt32(n->value));
        else if (auto f = std::dynamic_pointer_cast<Float>(e)) cels.push_back(llvm::ConstantFP::get(builder->getDoubleTy(), f->value));
        else if (auto b = std::dynamic_pointer_cast<Bool>(e)) cels.push_back(builder->getInt1(b->value ? 1 : 0));
        else if (auto s = std::dynamic_pointer_cast<String>(e)) {
            llvm::Constant* g = builder->CreateGlobalString(s->value, "str");
            cels.push_back(llvm::ConstantStruct::get(
                slice_type_for("string"),
                {g, builder->getInt32((int)s->value.size())}));
        }
        else if (auto inner = std::dynamic_pointer_cast<ArrayLit>(e)) cels.push_back(build_array_constant(*inner));
        else error("Array elements must be literals of a single type");
    }
    return llvm::ConstantArray::get(llvm::cast<llvm::ArrayType>(arr_ty), cels);
}

llvm::Value* CodeGenerator::gen_index_ptr(const Index& top, llvm::Type*& elem_ty) {
    std::vector<const Index*> chain;
    const Expr* cur = &top;
    while (auto ix = dynamic_cast<const Index*>(cur)) {
        chain.push_back(ix);
        cur = ix->object.get();
    }
    auto var = dynamic_cast<const Variable*>(cur);
    auto ma = dynamic_cast<const MemberAccess*>(cur);

    llvm::Type* arr_ty = nullptr;
    llvm::Value* ptr = nullptr;
    llvm::Type* cur_arr = nullptr;
    bool is_open = false;
    llvm::Value* open_len = nullptr;
    llvm::Type* open_elem = nullptr;

    if (var) {
        llvm::Value* alloc = lookup_var(var->name, arr_ty);
        if (!alloc) error("Variable not found: " + var->name);
        if (is_ref_var(var->name)) {
            // Ref/out storage holds the caller's array address: load it first.
            ptr = builder->CreateLoad(builder->getPtrTy(), alloc, var->name + ".ref");
            cur_arr = arr_ty;
            is_open = false;
        } else {
            ptr = alloc;
            cur_arr = arr_ty;
            is_open = is_open_array(var->name);
            if (is_open) {
                // The variable stores a slice { data*, len } — load the whole value.
                auto slice = builder->CreateLoad(arr_ty, alloc, var->name);
                ptr = builder->CreateExtractValue(slice, 0, var->name + ".ptr");
                open_len = builder->CreateExtractValue(slice, 1, var->name + ".len");
                open_elem = open_array_elem_type(var->name);
            } else {
                if (!arr_ty->isArrayTy()) error("Variable '" + var->name + "' is not an array");
            }
        }
    } else if (ma) {
        // Struct member access yielding a slice: b.items[0]
        llvm::Type* fty = nullptr;
        llvm::Value* fptr = gen_member_ptr_inner(*ma, fty);
        if (!is_slice_ty(fty)) error("Field '" + ma->member + "' is not an open array");
        auto slice = builder->CreateLoad(fty, fptr, ma->member + ".val");
        is_open = true;
        open_elem = slice_elem_type(llvm::cast<llvm::StructType>(fty));
        open_len = builder->CreateExtractValue(slice, 1, ma->member + ".len");
        ptr = builder->CreateExtractValue(slice, 0, ma->member + ".ptr");
    } else {
        error("Invalid array access target");
    }

    for (auto it = chain.rbegin(); it != chain.rend(); ++it) {
        llvm::Value* idx = generate_expr((*it)->index);
        if (!idx) error("Invalid array index expression");
        if (!idx->getType()->isIntegerTy(32)) error("Array index must be an integer");
        int dim = is_open ? -1 : (int)cur_arr->getArrayNumElements();

        // SOS / proof-carrying safety: when the index (and, for open arrays, the
        // length) is a compile-time constant inside bounds, the runtime OOB
        // check is provably redundant and dropped; the optimizer still emits
        // an in-bounds GEP.
        bool safe_const = false;
        if (auto cidx = llvm::dyn_cast<llvm::ConstantInt>(idx)) {
            long long v = cidx->getSExtValue();
            if (dim >= 0) {
                safe_const = v >= 0 && v < dim;
            } else if (auto clen = llvm::dyn_cast<llvm::ConstantInt>(open_len)) {
                safe_const = v >= 0 && v < clen->getSExtValue();
            }
        }

        bool safe_hot_counter = false;
        if (hot_bounds_.counter_slot && var && !is_ref_var(var->name)
            && !is_open && chain.size() == 1 && dim > 0
            && !cur_arr->getArrayElementType()->isAggregateType()
            && hot_bounds_.limit <= static_cast<unsigned>(dim)) {
            if (auto* counter = dynamic_cast<const Variable*>((*it)->index.get())) {
                llvm::Type* ty = nullptr;
                safe_hot_counter = lookup_var(counter->name, ty) == hot_bounds_.counter_slot;
            }
        }

        if (sos_report_ && safe_hot_counter && !safe_const) ++sos_summary_.hot_bounds_elided;
        if (!safe_const && !safe_hot_counter) {
            llvm::Value* neg = builder->CreateICmpSLT(idx, builder->getInt32(0));
            llvm::Value* huge;
            if (dim >= 0) {
                huge = builder->CreateICmpSGE(idx, builder->getInt32(dim));
            } else {
                huge = builder->CreateICmpSGE(idx, open_len);
            }
            llvm::Value* oob = builder->CreateOr(neg, huge, "oob");

            auto ok = llvm::BasicBlock::Create(*context, "idxok", builder->GetInsertBlock()->getParent());
            auto fail = llvm::BasicBlock::Create(*context, "idxfail", builder->GetInsertBlock()->getParent());
            builder->CreateCondBr(oob, fail, ok);
            builder->SetInsertPoint(fail);
            builder->CreateCall(oob_func, {idx, dim >= 0 ? builder->getInt32(dim) : open_len});
            builder->CreateUnreachable();

            builder->SetInsertPoint(ok);
        }
        if (is_open) {
            ptr = builder->CreateInBoundsGEP(open_elem, ptr, {idx}, "idx");
        } else {
            llvm::Type* el = cur_arr->getArrayElementType();
            ptr = builder->CreateInBoundsGEP(cur_arr, ptr, {builder->getInt32(0), idx}, "idx");
            cur_arr = el;
        }
    }
    elem_ty = is_open ? open_elem : cur_arr;
    return ptr;
}

// Allocates elem[sz] in the arena (zeroed) and returns a slice handle.
// Supports a constant size (new int[16]) or a runtime expression (new int[n]).
llvm::Value* CodeGenerator::gen_new(const New& n) {
    llvm::Type* elem;
    if (n.base == "string") {
        elem = slice_type_for("string");
    } else {
        elem = scalar_type_for(n.base);
        if (!elem) {
            auto it = struct_types.find(n.base);
            if (it == struct_types.end()) error("Unknown type in new: " + n.base);
            elem = it->second;
        }
    }

    llvm::Value* count = generate_expr(n.size);
    if (!count) error("new requires an explicit array size, e.g. new int[16]");
    if (!count->getType()->isIntegerTy() || count->getType()->isIntegerTy(1)) {
        error("Array size for new must be an integer");
    }

    const uint64_t elem_bytes = module->getDataLayout().getTypeAllocSize(elem);
    const uint64_t max_bytes = std::numeric_limits<int32_t>::max();
    const uint64_t max_count = elem_bytes == 0 ? max_bytes : max_bytes / elem_bytes;
    const bool unsigned_count = type_is_unsigned(expr_type_name(n.size));
    auto* count64 = unsigned_count
        ? builder->CreateZExtOrTrunc(count, builder->getInt64Ty(), "new.count")
        : builder->CreateSExtOrTrunc(count, builder->getInt64Ty(), "new.count");

    // Check the full-width count before narrowing it for the slice or the allocator.
    if (auto* constant = llvm::dyn_cast<llvm::ConstantInt>(count64)) {
        if (constant->isZero() || (!unsigned_count && constant->isNegative())) {
            error("new requires an explicit positive array size, e.g. new int[16]");
        }
        if (constant->getZExtValue() > max_count) {
            error("array size exceeds the allocation limit");
        }
    } else {
        auto* nonzero = builder->CreateICmpNE(count64, builder->getInt64(0));
        auto* fits = builder->CreateICmpULE(count64, builder->getInt64(max_count));
        auto* function = builder->GetInsertBlock()->getParent();
        auto* valid = llvm::BasicBlock::Create(*context, "new.valid", function);
        auto* invalid = llvm::BasicBlock::Create(*context, "new.invalid", function);
        builder->CreateCondBr(builder->CreateAnd(nonzero, fits), valid, invalid);
        builder->SetInsertPoint(invalid);
        auto fail = module->getOrInsertFunction(
            "__aevix_invalid_array_length",
            llvm::FunctionType::get(builder->getVoidTy(), false));
        builder->CreateCall(fail);
        builder->CreateUnreachable();
        builder->SetInsertPoint(valid);
    }

    auto* size = builder->CreateTrunc(count64, builder->getInt32Ty(), "new.length");
    auto* bytes64 = builder->CreateMul(count64, builder->getInt64(elem_bytes), "bytes");
    auto* bytes32 = builder->CreateTrunc(bytes64, builder->getInt32Ty(), "bytes32");

    if (auto c = llvm::dyn_cast<llvm::ConstantInt>(size)) {
        const uint64_t nval = c->getZExtValue();
        const uint64_t SOS_STACK_PROMOTE_BYTES = 1024;
        // Outside an epoch a slice can be stored in a global and outlive the caller.
        // Inside a loop each execution needs fresh storage without growing the stack.
        const bool promote = epoch_depth() > 0 && loop_depth_ == 0 &&
                             !function_may_escape_ && elem->isIntegerTy() &&
                             nval * elem_bytes <= SOS_STACK_PROMOTE_BYTES;
        // Each proven declaration site owns a separate entry-block slot.
        // Cap total extra storage per activation, including in recursive calls.
        constexpr unsigned FRAME_SCRATCH_BUDGET = 4096;
        unsigned* used = nullptr;
        if (reusable_epoch_scratch_ == &n && elem->isIntegerTy(32)) {
            auto* function = builder->GetInsertBlock()->getParent();
            used = &frame_scratch_bytes_[function];
        }
        const bool reuse = used && nval * elem_bytes <= FRAME_SCRATCH_BUDGET - *used;
        if (sos_report_ && used && !reuse) ++sos_summary_.scratch_budget;
        if (promote || reuse) {
            llvm::ArrayType* aty = llvm::ArrayType::get(elem, nval);
            llvm::Value* ptr;
            if (reuse) {
                *used += static_cast<unsigned>(nval * elem_bytes);
                if (sos_report_) {
                    ++sos_summary_.scratch_sites;
                    sos_summary_.scratch_bytes += static_cast<unsigned>(nval * elem_bytes);
                }
                ptr = create_alloca(aty, nullptr, "sos.epoch.scratch");
            } else {
                ptr = builder->CreateAlloca(aty, nullptr, "sos.stack");
            }
            // Only the allocation moves: initialization still executes at the
            // original site, on every iteration and before any possible read.
            llvm::Function* memset_fn = llvm::Intrinsic::getOrInsertDeclaration(
                module.get(), llvm::Intrinsic::memset, llvm::Type::getVoidTy(*context),
                {llvm::PointerType::getUnqual(*context), builder->getInt8Ty(),
                 builder->getInt64Ty(), builder->getInt1Ty()});
            builder->CreateCall(memset_fn, {ptr, builder->getInt8(0), bytes64, builder->getInt1(false)});
            emit_prefetch(ptr);
            return make_slice(ptr, n.base == "string" ? "string[]" : n.base, elem, size);
        }
    }

    llvm::Value* ptr = builder->CreateCall(alloc_func, {bytes32}, "new.ptr");

    llvm::Function* memset_fn = llvm::Intrinsic::getOrInsertDeclaration(
        module.get(), llvm::Intrinsic::memset, llvm::Type::getVoidTy(*context),
        {llvm::PointerType::getUnqual(*context), builder->getInt8Ty(),
         builder->getInt64Ty(), builder->getInt1Ty()});
    builder->CreateCall(memset_fn, {ptr, builder->getInt8(0), bytes64, builder->getInt1(false)});

    emit_prefetch(ptr);

    return make_slice(ptr, n.base == "string" ? "string[]" : n.base, elem, size);
}

// Copies a stack array value into fresh arena memory, returning a slice.
// Used when an int[] function returns a fixed (stack) array literal/value.
llvm::Value* CodeGenerator::copy_array_to_slice(llvm::Value* arr_val, llvm::StructType* slice_ty) {
    auto at = llvm::cast<llvm::ArrayType>(arr_val->getType());
    llvm::Type* elem = at->getElementType();
    uint64_t elem_bytes = module->getDataLayout().getTypeAllocSize(elem);
    llvm::Value* bytes64 = llvm::ConstantInt::get(builder->getInt64Ty(), elem_bytes * at->getNumElements());
    llvm::Value* bytes32 = builder->CreateTrunc(bytes64, builder->getInt32Ty(), "bytes");
    llvm::Value* arena_ptr = builder->CreateCall(alloc_func, {bytes32}, "ret.ptr");
    emit_prefetch(arena_ptr);
    for (uint64_t i = 0; i < at->getNumElements(); ++i) {
        llvm::Value* ep = builder->CreateInBoundsGEP(elem, arena_ptr, {builder->getInt32((uint32_t)i)}, "ret.elem");
        llvm::Value* ev = builder->CreateExtractValue(arr_val, i, "elem");
        builder->CreateStore(ev, ep);
    }
    return make_slice(arena_ptr, slice_bases[slice_ty], elem, builder->getInt32((int)at->getNumElements()));
}

// Brings a value into a slice form for a slice-typed destination (field, var,
// argument). Slices pass through unchanged; stack fixed arrays are copied into
// the arena so the slice owns its data instead of pointing into the caller's
// stack frame. Anything else is a type error.
llvm::Value* CodeGenerator::coerce_to_slice(llvm::Value* val, llvm::StructType* slice_ty, const std::string& ctx) {
    if (val->getType() == slice_ty) return val;
    if (val->getType()->isArrayTy()) {
        auto at = llvm::cast<llvm::ArrayType>(val->getType());
        if (at->getElementType() == slice_elem_type(slice_ty)) {
            return copy_array_to_slice(val, slice_ty);
        }
    }
    error(ctx);
    return nullptr;
}

// Emits a runtime loop that prints an open array as [a, b, c].
void CodeGenerator::emit_slice_print(llvm::Value* slice) {
    emit_slice_print(slice, true);
}

void CodeGenerator::emit_slice_print(llvm::Value* slice, bool trailing_newline) {
    llvm::Type* elem = slice_elem_type(llvm::cast<llvm::StructType>(slice->getType()));

    auto ptr_val = builder->CreateExtractValue(slice, 0, "sp.ptr");
    auto len_val = builder->CreateExtractValue(slice, 1, "sp.len");

    llvm::FunctionType* printf_ft = llvm::FunctionType::get(builder->getInt32Ty(), llvm::PointerType::getUnqual(*context), true);
    auto printf_func = module->getOrInsertFunction("printf", printf_ft);
    auto open_br = builder->CreateGlobalString("[", "open_br");
    builder->CreateCall(printf_func, {open_br});

    llvm::Function* func = builder->GetInsertBlock()->getParent();
    auto head = llvm::BasicBlock::Create(*context, "sp.head", func);
    auto body = llvm::BasicBlock::Create(*context, "sp.body", func);
    auto merge = llvm::BasicBlock::Create(*context, "sp.end");

    auto idx = create_alloca(builder->getInt32Ty(), nullptr, "sp.i");
    builder->CreateStore(builder->getInt32(0), idx);
    builder->CreateBr(head);
    builder->SetInsertPoint(head);
    auto icur = builder->CreateLoad(builder->getInt32Ty(), idx, "sp.i.cur");
    auto cmp = builder->CreateICmpSLT(icur, len_val, "sp.cmp");
    builder->CreateCondBr(cmp, body, merge);

    builder->SetInsertPoint(body);
    auto isfirst = builder->CreateICmpEQ(icur, builder->getInt32(0), "sp.first");
    auto comma_block = llvm::BasicBlock::Create(*context, "sp.comma", func);
    auto nocomma_block = llvm::BasicBlock::Create(*context, "sp.nocomma", func);
    auto cont_block = llvm::BasicBlock::Create(*context, "sp.cont", func);
    builder->CreateCondBr(isfirst, nocomma_block, comma_block);
    builder->SetInsertPoint(comma_block);
    auto comma = builder->CreateGlobalString(", ", "comma");
    builder->CreateCall(printf_func, {comma});
    builder->CreateBr(cont_block);
    builder->SetInsertPoint(nocomma_block);
    builder->CreateBr(cont_block);
    builder->SetInsertPoint(cont_block);

    auto ep = builder->CreateInBoundsGEP(elem, ptr_val, {icur}, "sp.elem");
    auto ev = builder->CreateLoad(elem, ep, "sp.val");
    if (is_string_slice(elem)) {
        auto quote = builder->CreateGlobalString("\"", "sq");
        builder->CreateCall(printf_func, {quote});
        emit_print_scalar(ev, "string");
        builder->CreateCall(printf_func, {quote});
    }
    else if (elem->isStructTy()) {
        emit_print_struct_inline(ev, lltype_to_name(elem));
    }
    else {
        emit_print_scalar(ev, lltype_to_name(elem));
    }

    auto inext = builder->CreateAdd(icur, builder->getInt32(1), "sp.i.next");
    builder->CreateStore(inext, idx);
    builder->CreateBr(head);

    func->insert(func->end(), merge);
    builder->SetInsertPoint(merge);
    auto close_br = builder->CreateGlobalString(trailing_newline ? "]\n" : "]", "close_br");
    builder->CreateCall(printf_func, {close_br});
}

// ============================================================================
// Expressions: Literals, Arithmetic, Comparisons, Logic, Calls
// ============================================================================

llvm::Value* CodeGenerator::generate_expr(const std::shared_ptr<Expr>& expr) {
    if (!expr) return nullptr;
    if (expr->line > 0) {
        current_line = expr->line;
        current_col = expr->col;
    }

    if (auto num = std::dynamic_pointer_cast<Number>(expr)) return builder->getInt32(num->value);
    if (auto fl = std::dynamic_pointer_cast<Float>(expr)) return llvm::ConstantFP::get(builder->getDoubleTy(), fl->value);
    if (auto b = std::dynamic_pointer_cast<Bool>(expr)) return builder->getInt1(b->value ? 1 : 0);
    if (auto s = std::dynamic_pointer_cast<String>(expr)) {
        auto g = builder->CreateGlobalString(s->value, "str");
        return make_string_slice(g, builder->getInt32((int)s->value.size()));
    }
    if (auto var = std::dynamic_pointer_cast<Variable>(expr)) {
        llvm::Type* ty = nullptr;
        llvm::Value* alloc = lookup_var(var->name, ty);
        if (!alloc) error("Variable not found: " + var->name);
        llvm::Value* addr = alloc;
        if (is_ref_var(var->name)) {
            // Ref/out param storage holds the caller's address: load it first.
            addr = builder->CreateLoad(builder->getPtrTy(), alloc, var->name + ".ref");
        }
        return builder->CreateLoad(ty, addr, var->name);
    }
    if (auto al = std::dynamic_pointer_cast<ArrayLit>(expr)) {
        std::string en = array_elem_type_name(*al);
        llvm::Type* arr_ty = build_array_type(*al);
        llvm::Value* tmp = create_alloca(arr_ty, nullptr, "arr.tmp");
        for (std::size_t i = 0; i < al->elements.size(); ++i) {
            llvm::Value* ev = coerce_expr_to(al->elements[i], en);
            if (!ev) return nullptr;
            llvm::Value* eptr = builder->CreateInBoundsGEP(arr_ty, tmp, {builder->getInt32(0), builder->getInt32((int)i)}, "arr.elem");
            builder->CreateStore(ev, eptr);
        }
        return builder->CreateLoad(arr_ty, tmp, "arr.val");
    }
    if (auto ix = std::dynamic_pointer_cast<Index>(expr)) {
        llvm::Type* elem_ty = nullptr;
        llvm::Value* ptr = gen_index_ptr(*ix, elem_ty);
        return builder->CreateLoad(elem_ty, ptr, "idxtmp");
    }
    if (auto ma = std::dynamic_pointer_cast<MemberAccess>(expr)) {
        // Color.red: an enum variant is a compile-time i32 index.
        if (is_enum_variant_expr(expr)) {
            auto vobj = std::dynamic_pointer_cast<Variable>(ma->object);
            int idx = enum_variant_index(vobj->name, ma->member);
            if (payload_layouts_.count(vobj->name)) return payload_value(vobj->name, idx, {});
            if (idx < 0) error("Unknown enum variant: " + vobj->name + "." + ma->member);
            return builder->getInt32(idx);
        }
        llvm::Type* fty = nullptr;
        llvm::Value* ptr = gen_member_ptr_inner(*ma, fty);
        return builder->CreateLoad(fty, ptr, "field");
    }
    if (auto sl = std::dynamic_pointer_cast<StructLiteral>(expr)) {
        return build_struct_literal(*sl);
    }
    if (auto n = std::dynamic_pointer_cast<New>(expr)) {
        return gen_new(*n);
    }
    if (auto call = std::dynamic_pointer_cast<Call>(expr)) {
        const auto period = call->callee.rfind('.');
        if (period != std::string::npos) {
            auto owner = call->callee.substr(0, period);
            if (auto t = payload_layouts_.find(owner); t != payload_layouts_.end()) {
                const auto tag = enum_variant_index(owner, call->callee.substr(period + 1));
                if (call->args.size() != 1 || !call->explicit_ref_args.empty())
                    error("Enum constructor requires one by-value payload");
                return payload_value(owner, tag, call->args[0]);
            }
        }
        // Handle len() builtin
        if (call->callee == "len" && call->args.size() == 1) {
            auto av = generate_expr(call->args[0]);
            if (!av) return nullptr;
            if (av->getType()->isArrayTy()) {
                return builder->getInt32((int)llvm::cast<llvm::ArrayType>(av->getType())->getNumElements());
            }
            if (is_slice_ty(av->getType())) {
                return builder->CreateExtractValue(av, 1, "len");
            }
            error("len() requires an array variable");
        }

        if (call->callee == "arena_epoch_id" && call->args.empty()) {
            auto* signature = llvm::FunctionType::get(builder->getInt64Ty(), {}, false);
            auto callee = module->getOrInsertFunction("__aevix_arena_epoch_id", signature);
            return builder->CreateCall(callee);
        }

        // argc() -> int (arguments after the program name)
        if (call->callee == "argc" && call->args.empty()) {
            auto n = builder->CreateLoad(builder->getInt32Ty(), argc_global, "argc");
            return builder->CreateSub(n, builder->getInt32(1), "nargs");
        }

        // arg(i) -> string: i-th CLI argument (arena copy)
        if (call->callee == "arg" && call->args.size() == 1) {
            auto idx = generate_expr(call->args[0]);
            if (!idx) return nullptr;
            if (!idx->getType()->isIntegerTy(32)) error("arg() requires an integer index");
            auto n = builder->CreateLoad(builder->getInt32Ty(), argc_global, "argc");
            auto last = builder->CreateSub(n, builder->getInt32(1), "last");
            auto neg = builder->CreateICmpSLT(idx, builder->getInt32(0));
            auto too = builder->CreateICmpSGE(idx, last);
            auto oob = builder->CreateOr(neg, too, "arg.oob");
            auto fn = builder->GetInsertBlock()->getParent();
            auto bad = llvm::BasicBlock::Create(*context, "arg.bad", fn);
            auto ok = llvm::BasicBlock::Create(*context, "arg.ok", fn);
            auto cont = llvm::BasicBlock::Create(*context, "arg.cont", fn);
            builder->CreateCondBr(oob, bad, ok);
            builder->SetInsertPoint(bad);
            auto empt = make_string_slice(builder->CreateGlobalString("", "arg.empty"), builder->getInt32(0));
            builder->CreateBr(cont);
            builder->SetInsertPoint(ok);
            auto argv_ptr = builder->CreateLoad(llvm::PointerType::getUnqual(*context)->getPointerTo(), argv_global, "arg.argv");
            auto slot = builder->CreateInBoundsGEP(llvm::PointerType::getUnqual(*context), argv_ptr,
                builder->CreateAdd(idx, builder->getInt32(1), "argv.idx"), "arg.slot");
            auto cstr = builder->CreateLoad(llvm::PointerType::getUnqual(*context), slot, "arg.cstr");
            auto clen = builder->CreateCall(strlen_func, {cstr}, "arg.clen");
            auto b32 = builder->CreateTrunc(builder->CreateZExt(clen, builder->getInt64Ty()), builder->getInt32Ty(), "arg.b32");
            auto buf = builder->CreateCall(alloc_func, {b32}, "arg.buf");
            emit_prefetch(buf);
            llvm::Function* memcpy_fn = llvm::Intrinsic::getOrInsertDeclaration(
                module.get(), llvm::Intrinsic::memcpy, llvm::Type::getVoidTy(*context),
                {llvm::PointerType::getUnqual(*context), llvm::PointerType::getUnqual(*context),
                 builder->getInt64Ty(), builder->getInt1Ty()});
            builder->CreateCall(memcpy_fn, {buf, cstr, builder->CreateZExt(clen, builder->getInt64Ty(), "arg.cpy"), builder->getInt1(false)});
            auto real = make_string_slice(buf, clen);
            builder->CreateBr(cont);
            builder->SetInsertPoint(cont);
            llvm::Value* merged = builder->CreatePHI(slice_type_for("string"), 2, "arg.sel");
            auto merphi = llvm::cast<llvm::PHINode>(merged);
            merphi->addIncoming(empt, bad);
            merphi->addIncoming(real, ok);
            return merged;
        }

        // assert(cond): if false, print error and exit(1). When the condition
        // is a compile-time constant, the check is discharged by the compiler:
        // a false literal becomes an error, a true literal is dropped.
        if (call->callee == "assert" && call->args.size() == 1) {
            auto cond = generate_expr(call->args[0]);
            if (!cond) return nullptr;
            // Reuse LLVM's folded value so comparisons use the same coercions
            // and predicates as every other expression.
            if (auto value = llvm::dyn_cast<llvm::ConstantInt>(cond)) {
                if (value->isZero()) error("assertion failed at compile time");
                return nullptr;
            }
            if (!cond->getType()->isIntegerTy())
                error("assert() requires an integer or bool condition");
            if (!cond->getType()->isIntegerTy(32)) {
                if (!cond->getType()->isIntegerTy(1)) {
                    cond = builder->CreateICmpNE(
                        cond, llvm::ConstantInt::get(cond->getType(), 0), "assert.nonzero");
                }
                cond = builder->CreateZExt(cond, builder->getInt32Ty(), "assert.ext");
            }
            builder->CreateCall(assert_func, {cond});
            return nullptr;
        }

        // exit(n): terminate the program with a status code.
        if (call->callee == "exit" && call->args.size() == 1) {
            auto v = generate_expr(call->args[0]);
            if (!v) return nullptr;
            if (!v->getType()->isIntegerTy(32)) error("exit() requires an integer code");
            builder->CreateCall(exit_func, {v});
            builder->CreateUnreachable();
            auto dead = llvm::BasicBlock::Create(*context, "exit.dead", builder->GetInsertBlock()->getParent());
            builder->SetInsertPoint(dead);
            return nullptr;
        }

        // rand(max) -> int: random int in [0, max)
        if (call->callee == "rand" && call->args.size() == 1) {
            auto v = generate_expr(call->args[0]);
            if (!v) return nullptr;
            if (!v->getType()->isIntegerTy(32)) error("rand() requires an integer max value");
            return builder->CreateCall(rand_func, {v}, "rand");
        }

        // trim(s) -> string: strip leading/trailing whitespace
        if (call->callee == "trim" && call->args.size() == 1) {
            auto sv = generate_expr(call->args[0]);
            if (!sv) return nullptr;
            if (!is_string_slice(sv->getType())) error("trim() requires a string");
            auto sp = builder->CreateExtractValue(sv, 0, "trim.sp");
            auto sl = builder->CreateExtractValue(sv, 1, "trim.sl");
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "trim.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "trim.l");
            builder->CreateCall(trim_func, {sp, sl, p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "trim.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "trim.rl");
            return make_string_slice(rp, rl);
        }

        // contains(haystack, needle) -> bool
        if (call->callee == "contains" && call->args.size() == 2) {
            auto hv = generate_expr(call->args[0]);
            auto nv = generate_expr(call->args[1]);
            if (!hv || !nv) return nullptr;
            if (!is_string_slice(hv->getType())) error("contains() arg1 must be a string");
            if (!is_string_slice(nv->getType())) error("contains() arg2 must be a string");
            auto hp = builder->CreateExtractValue(hv, 0, "c.hp");
            auto hl = builder->CreateExtractValue(hv, 1, "c.hl");
            auto np = builder->CreateExtractValue(nv, 0, "c.np");
            auto nl = builder->CreateExtractValue(nv, 1, "c.nl");
            auto r = builder->CreateCall(contains_func, {hp, hl, np, nl}, "contains");
            return builder->CreateTrunc(r, builder->getInt1Ty(), "contains.b");
        }

        // replace(s, old, new) -> string: replace all occurrences
        if (call->callee == "replace" && call->args.size() == 3) {
            auto sv = generate_expr(call->args[0]);
            auto ov = generate_expr(call->args[1]);
            auto nv = generate_expr(call->args[2]);
            if (!sv || !ov || !nv) return nullptr;
            if (!is_string_slice(sv->getType())) error("replace() arg1 must be a string");
            if (!is_string_slice(ov->getType())) error("replace() arg2 must be a string");
            if (!is_string_slice(nv->getType())) error("replace() arg3 must be a string");
            auto sp = builder->CreateExtractValue(sv, 0, "r.sp");
            auto sl = builder->CreateExtractValue(sv, 1, "r.sl");
            auto op = builder->CreateExtractValue(ov, 0, "r.op");
            auto ol = builder->CreateExtractValue(ov, 1, "r.ol");
            auto np = builder->CreateExtractValue(nv, 0, "r.np");
            auto nl = builder->CreateExtractValue(nv, 1, "r.nl");
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "r.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "r.l");
            builder->CreateCall(replace_func, {sp, sl, op, ol, np, nl, p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "r.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "r.rl");
            return make_string_slice(rp, rl);
        }

        // upper(s) -> string
        if (call->callee == "upper" && call->args.size() == 1) {
            auto sv = generate_expr(call->args[0]);
            if (!sv) return nullptr;
            if (!is_string_slice(sv->getType())) error("upper() requires a string");
            auto sp = builder->CreateExtractValue(sv, 0, "u.sp");
            auto sl = builder->CreateExtractValue(sv, 1, "u.sl");
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "u.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "u.l");
            builder->CreateCall(upper_func, {sp, sl, p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "u.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "u.rl");
            return make_string_slice(rp, rl);
        }

        // lower(s) -> string
        if (call->callee == "lower" && call->args.size() == 1) {
            auto sv = generate_expr(call->args[0]);
            if (!sv) return nullptr;
            if (!is_string_slice(sv->getType())) error("lower() requires a string");
            auto sp = builder->CreateExtractValue(sv, 0, "lo.sp");
            auto sl = builder->CreateExtractValue(sv, 1, "lo.sl");
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "lo.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "lo.l");
            builder->CreateCall(lower_func, {sp, sl, p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "lo.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "lo.rl");
            return make_string_slice(rp, rl);
        }

        // startswith(s, prefix) -> bool
        if (call->callee == "startswith" && call->args.size() == 2) {
            auto sv = generate_expr(call->args[0]);
            auto pv = generate_expr(call->args[1]);
            if (!sv || !pv) return nullptr;
            if (!is_string_slice(sv->getType())) error("startswith() arg1 must be a string");
            if (!is_string_slice(pv->getType())) error("startswith() arg2 must be a string");
            auto sp = builder->CreateExtractValue(sv, 0, "sw.sp");
            auto sl = builder->CreateExtractValue(sv, 1, "sw.sl");
            auto pp = builder->CreateExtractValue(pv, 0, "sw.pp");
            auto pl = builder->CreateExtractValue(pv, 1, "sw.pl");
            auto r = builder->CreateCall(startswith_func, {sp, sl, pp, pl}, "startswith");
            return builder->CreateTrunc(r, builder->getInt1Ty(), "startswith.b");
        }

        // endswith(s, suffix) -> bool
        if (call->callee == "endswith" && call->args.size() == 2) {
            auto sv = generate_expr(call->args[0]);
            auto pv = generate_expr(call->args[1]);
            if (!sv || !pv) return nullptr;
            if (!is_string_slice(sv->getType())) error("endswith() arg1 must be a string");
            if (!is_string_slice(pv->getType())) error("endswith() arg2 must be a string");
            auto sp = builder->CreateExtractValue(sv, 0, "ew.sp");
            auto sl = builder->CreateExtractValue(sv, 1, "ew.sl");
            auto pp = builder->CreateExtractValue(pv, 0, "ew.pp");
            auto pl = builder->CreateExtractValue(pv, 1, "ew.pl");
            auto r = builder->CreateCall(endswith_func, {sp, sl, pp, pl}, "endswith");
            return builder->CreateTrunc(r, builder->getInt1Ty(), "endswith.b");
        }

        // char_at(s, index) -> string
        if (call->callee == "char_at" && call->args.size() == 2) {
            auto sv = generate_expr(call->args[0]);
            auto iv = generate_expr(call->args[1]);
            if (!sv || !iv) return nullptr;
            if (!is_string_slice(sv->getType())) error("char_at() arg1 must be a string");
            if (!iv->getType()->isIntegerTy(32)) error("char_at() arg2 must be an int");
            auto sp = builder->CreateExtractValue(sv, 0, "ca.sp");
            auto sl = builder->CreateExtractValue(sv, 1, "ca.sl");
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "ca.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "ca.l");
            builder->CreateCall(char_at_func, {sp, sl, iv, p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "ca.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "ca.rl");
            return make_string_slice(rp, rl);
        }

        if (call->callee == "byte_at" && call->args.size() == 2) {
            auto sv = generate_expr(call->args[0]);
            auto iv = generate_expr(call->args[1]);
            if (!sv || !iv) return nullptr;
            if (!is_string_slice(sv->getType())) error("byte_at() first argument must be a string");
            if (!iv->getType()->isIntegerTy(32)) error("byte_at() second argument must be an int");
            auto ptr = builder->CreateExtractValue(sv, 0, "byte_at.ptr");
            auto len = builder->CreateExtractValue(sv, 1, "byte_at.len");
            return builder->CreateCall(byte_at_func, {ptr, len, iv}, "byte_at");
        }

        if (const auto fixed = aevix::fixed_conversion_target(call->callee); !fixed.empty()) {
            if (call->args.size() != 1) error(call->callee + "() expects one argument");
            auto* number = generate_expr(call->args[0]);
            if (!number) return nullptr;
            const auto source = expr_type_name(call->args[0]);
            const std::string dest(fixed);
            if (dest == "u8" || dest == "i64") {
                // Preserve legacy integer-only casts with integer bit semantics.
                if (!number->getType()->isIntegerTy()) error(call->callee + "() requires an integer");
                return builder->CreateIntCast(number, llvm_type_from_name(dest),
                    !type_is_unsigned(source), "int.cast");
            }
            if (!is_numeric_type_name(source)) error(call->callee + "() requires a number");
            if (is_float_type_name(dest)) return coerce_numeric(number, source, dest);

            const bool dst_unsigned = type_is_unsigned(dest);
            const unsigned width = type_width_bits(dest);
            auto* target = llvm_type_from_name(dest);
            if (number->getType()->isIntegerTy()) {
                auto* wide = builder->CreateIntCast(number, builder->getInt128Ty(),
                    !type_is_unsigned(source), "cast.wide");
                const llvm::APInt minimum = dst_unsigned ? llvm::APInt(128, 0)
                    : llvm::APInt::getSignedMinValue(width).sext(128);
                const llvm::APInt maximum = (dst_unsigned ? llvm::APInt::getMaxValue(width)
                    : llvm::APInt::getSignedMaxValue(width)).zext(128);
                auto* valid = builder->CreateAnd(
                    builder->CreateICmpSGE(wide, builder->getInt(minimum)),
                    builder->CreateICmpSLE(wide, builder->getInt(maximum)));
                if (!guard_numeric_conversion(*builder, valid)) return llvm::Constant::getNullValue(target);
                return builder->CreateIntCast(number, target, !type_is_unsigned(source), "int.cast");
            }

            // Floating input is truncated toward zero before a range check.
            // Ordered comparisons reject both NaN and infinity. Powers of two
            // are exactly representable even when an integer maximum is not.
            auto* floating = number->getType();
            auto* trunc = llvm::Intrinsic::getOrInsertDeclaration(module.get(), llvm::Intrinsic::trunc, {floating});
            auto* integral = builder->CreateCall(trunc, {number}, "cast.integral");
            const double endpoint = std::ldexp(1.0, dst_unsigned ? width : width - 1);
            auto* valid = builder->CreateAnd(
                builder->CreateFCmpOGE(integral, llvm::ConstantFP::get(floating, dst_unsigned ? 0.0 : -endpoint)),
                builder->CreateFCmpOLT(integral, llvm::ConstantFP::get(floating, endpoint)));
            if (!guard_numeric_conversion(*builder, valid)) return llvm::Constant::getNullValue(target);
            return dst_unsigned ? builder->CreateFPToUI(integral, target, "fptoui")
                                : builder->CreateFPToSI(integral, target, "fptosi");
        }

        // Copy exactly count bytes into a fresh arena string.
        if (call->callee == "string_from_bytes" && call->args.size() == 2) {
            auto* pty = llvm::PointerType::getUnqual(*context);
            auto* i32 = builder->getInt32Ty();
            auto* bytes = generate_expr(call->args[0]);
            auto* count = generate_expr(call->args[1]);
            if (!bytes || !count) return nullptr;
            if (bytes->getType() != slice_type_for("u8") || !count->getType()->isIntegerTy(32))
                error("string_from_bytes() requires a u8[] and an int");
            auto* out_ptr = create_alloca(pty, nullptr, "bytes.str.ptr");
            auto* out_len = create_alloca(i32, nullptr, "bytes.str.len");
            auto copy = module->getOrInsertFunction("__aevix_string_from_bytes",
                llvm::FunctionType::get(builder->getVoidTy(), {pty, i32, i32, pty, pty}, false));
            builder->CreateCall(copy, {builder->CreateExtractValue(bytes, 0),
                builder->CreateExtractValue(bytes, 1), count, out_ptr, out_len});
            return make_string_slice(builder->CreateLoad(pty, out_ptr), builder->CreateLoad(i32, out_len));
        }

        // str_hash(s) -> int: stable FNV-1a hash for stdlib map/set keys
        if (call->callee == "str_hash" && call->args.size() == 1) {
            auto sv = generate_expr(call->args[0]);
            if (!sv) return nullptr;
            if (!is_string_slice(sv->getType())) error("str_hash() requires a string");
            auto sp = builder->CreateExtractValue(sv, 0, "sh.sp");
            auto sl = builder->CreateExtractValue(sv, 1, "sh.sl");
            return builder->CreateCall(str_hash_func, {sp, sl}, "strhash");
        }

        // join(arr, sep) -> string: docs order
        if (call->callee == "join" && call->args.size() == 2) {
            auto av = coerce_expr_to(call->args[0], "string[]");
            auto sv = coerce_expr_to(call->args[1], "string");
            if (!av || !sv) return nullptr;
            bool is_str_arr_slice = false;
            if (av->getType()->isStructTy()) {
                auto bit = slice_bases.find(llvm::cast<llvm::StructType>(av->getType()));
                is_str_arr_slice = (bit != slice_bases.end() && bit->second == "string[]");
            }
            if (!is_str_arr_slice) error("join() arg1 must be a string array");
            if (!is_string_slice(sv->getType())) error("join() arg2 must be a string (separator)");
            auto ap = builder->CreateExtractValue(av, 0, "j.ap");
            auto al = builder->CreateExtractValue(av, 1, "j.al");
            auto sp = builder->CreateExtractValue(sv, 0, "j.sp");
            auto sl = builder->CreateExtractValue(sv, 1, "j.sl");
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "j.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "j.l");
            builder->CreateCall(join_func, {sp, sl, ap, al, p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "j.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "j.rl");
            return make_string_slice(rp, rl);
        }

        // Float math intrinsics - use LLVM intrinsics
        if ((call->callee == "sqrt" || call->callee == "sin" || call->callee == "cos" ||
             call->callee == "tan" || call->callee == "log" || call->callee == "exp" ||
             call->callee == "floor" || call->callee == "ceil") && call->args.size() == 1) {
            auto av = generate_expr(call->args[0]);
            if (!av) return nullptr;
            if (!av->getType()->isDoubleTy() && !av->getType()->isFloatTy()) {
                error(call->callee + "() requires a float argument");
            }
            if (av->getType()->isFloatTy()) {
                av = builder->CreateFPExt(av, builder->getDoubleTy(), "promote");
            }
            llvm::Function* f = nullptr;
            llvm::Intrinsic::ID iid;
            if (call->callee == "sqrt") iid = llvm::Intrinsic::sqrt;
            else if (call->callee == "sin") iid = llvm::Intrinsic::sin;
            else if (call->callee == "cos") iid = llvm::Intrinsic::cos;
            else if (call->callee == "tan") iid = llvm::Intrinsic::tan;
            else if (call->callee == "log") iid = llvm::Intrinsic::log;
            else if (call->callee == "exp") iid = llvm::Intrinsic::exp;
            else if (call->callee == "floor") iid = llvm::Intrinsic::floor;
            else if (call->callee == "ceil") iid = llvm::Intrinsic::ceil;
            f = llvm::Intrinsic::getOrInsertDeclaration(module.get(), iid, {builder->getDoubleTy()});
            return builder->CreateCall(f, {av}, call->callee);
        }

        if (call->callee == "time_monotonic_ns" || call->callee == "time_sleep_ns") {
            auto* i64 = builder->getInt64Ty();
            auto* i32 = builder->getInt32Ty();
            if (call->callee == "time_monotonic_ns") {
                if (!call->args.empty()) error("time_monotonic_ns() expects no arguments");
                auto fn = module->getOrInsertFunction("__aevix_time_monotonic_ns",
                    llvm::FunctionType::get(i64, {}, false));
                return builder->CreateCall(fn, {});
            }
            if (call->args.size() != 1) error("time_sleep_ns() expects one argument");
            auto* duration = generate_expr(call->args[0]);
            if (!duration || !duration->getType()->isIntegerTy(64)) error("time_sleep_ns() duration must be i64");
            auto fn = module->getOrInsertFunction("__aevix_time_sleep_ns",
                llvm::FunctionType::get(i32, {i64}, false));
            return builder->CreateCall(fn, {duration});
        }

        // pow(base, exp) -> float
        if (call->callee == "pow" && call->args.size() == 2) {
            auto bv = generate_expr(call->args[0]);
            auto ev = generate_expr(call->args[1]);
            if (!bv || !ev) return nullptr;
            if (!bv->getType()->isDoubleTy() && !bv->getType()->isFloatTy()) {
                error("pow() first argument must be a float");
            }
            if (!ev->getType()->isDoubleTy() && !ev->getType()->isFloatTy()) {
                error("pow() second argument must be a float");
            }
            if (bv->getType()->isFloatTy()) bv = builder->CreateFPExt(bv, builder->getDoubleTy(), "promote");
            if (ev->getType()->isFloatTy()) ev = builder->CreateFPExt(ev, builder->getDoubleTy(), "promote");
            auto f = llvm::Intrinsic::getOrInsertDeclaration(module.get(), llvm::Intrinsic::pow, {builder->getDoubleTy()});
            return builder->CreateCall(f, {bv, ev}, "pow");
        }

        if (call->callee == "terminal_stdout_is_tty" || call->callee == "terminal_stdout_size") {
            if (!call->args.empty()) error(call->callee + "() expects no arguments");
            const bool dimensions = call->callee == "terminal_stdout_size";
            auto* result = dimensions ? builder->getInt64Ty() : builder->getInt32Ty();
            auto callee = module->getOrInsertFunction("__aevix_" + call->callee,
                llvm::FunctionType::get(result, {}, false));
            auto* value = builder->CreateCall(callee, {});
            if (dimensions) return value;
            return builder->CreateICmpNE(value, builder->getInt32(0));
        }

        if (call->callee == "terminal_keys_open" || call->callee == "terminal_keys_close" ||
            call->callee == "terminal_keys_read") {
            const size_t count = call->callee == "terminal_keys_open" ? 0 :
                (call->callee == "terminal_keys_close" ? 1 : 2);
            if (call->args.size() != count) error(call->callee + "() has invalid arity");
            auto* i32 = builder->getInt32Ty();
            std::vector<llvm::Value*> args;
            for (const auto& expression : call->args) {
                auto* value = generate_expr(expression);
                if (!value || !value->getType()->isIntegerTy(32))
                    error(call->callee + "() requires int arguments");
                args.push_back(value);
            }
            auto callee = module->getOrInsertFunction("__aevix_" + call->callee,
                llvm::FunctionType::get(i32, std::vector<llvm::Type*>(count, i32), false));
            auto* value = builder->CreateCall(callee, args);
            if (call->callee == "terminal_keys_close") {
                return builder->CreateICmpNE(value, builder->getInt32(0));
            }
            return value;
        }

        // Stream I/O. Sema validates arity and the exact operand types.
        if (call->callee == "file_open" || call->callee == "file_create" ||
            call->callee == "file_next" || call->callee == "file_status" ||
            call->callee == "file_close" || call->callee == "file_put" ||
            call->callee == "stderr_line" || call->callee == "stdout_put" ||
            call->callee == "file_replace" || call->callee == "file_stdin" ||
            call->callee == "file_contents" || call->callee == "file_atomic_open" ||
            call->callee == "file_atomic_commit" || call->callee == "file_open_checked" ||
            call->callee == "file_chunk" || call->callee == "dir_open" || call->callee == "dir_next" ||
            call->callee == "dir_status" || call->callee == "dir_close" ||
            call->callee == "fifo_input_open" || call->callee == "fifo_input_wait" || call->callee == "fifo_input_status" || call->callee == "fifo_input_close" || call->callee == "fifo_input_read") {
            auto* pty = llvm::PointerType::getUnqual(*context);
            auto* i32 = builder->getInt32Ty();
            auto runtime_call = [&](llvm::Type* result_type, std::vector<llvm::Value*> args) {
                std::vector<llvm::Type*> types;
                for (auto* arg : args) types.push_back(arg->getType());
                auto callee = module->getOrInsertFunction("__aevix_" + call->callee,
                    llvm::FunctionType::get(result_type, types, false));
                return builder->CreateCall(callee, args);
            };
            auto str_ptr = [&](llvm::Value* s) { return builder->CreateExtractValue(s, 0); };
            auto str_len = [&](llvm::Value* s) { return builder->CreateExtractValue(s, 1); };
            auto as_bool = [&](llvm::Value* v) { return builder->CreateICmpNE(v, builder->getInt32(0)); };

            if (call->callee == "file_stdin") return runtime_call(i32, {});
            auto* first = generate_expr(call->args[0]);
            if (!first) return nullptr;
            if (call->callee == "file_open" || call->callee == "file_create" ||
                call->callee == "file_atomic_open" || call->callee == "file_open_checked" || call->callee == "fifo_input_open")
                return runtime_call(i32, {str_ptr(first), str_len(first)});
            if (call->callee == "stderr_line" || call->callee == "stdout_put")
                return as_bool(runtime_call(i32, {str_ptr(first), str_len(first)}));
            if (call->callee == "file_status" || call->callee == "dir_status" || call->callee == "fifo_input_status") return runtime_call(i32, {first});
            if (call->callee == "file_close" || call->callee == "file_atomic_commit" || call->callee == "dir_close" || call->callee == "fifo_input_close") {
                return as_bool(runtime_call(i32, {first}));
            }

            if (call->callee == "dir_next") {
                auto* out_ptr = create_alloca(pty, nullptr, "dir.read.ptr");
                auto* out_len = create_alloca(i32, nullptr, "dir.read.len");
                runtime_call(builder->getVoidTy(), {first, out_ptr, out_len});
                return make_string_slice(builder->CreateLoad(pty, out_ptr), builder->CreateLoad(i32, out_len));
            }

            auto* second = generate_expr(call->args[1]);
            if (!second) return nullptr;
            if (call->callee == "fifo_input_wait") return runtime_call(i32, {first, second});
            if (call->callee == "dir_open")
                return runtime_call(i32, {str_ptr(first), str_len(first), second});
            if (call->callee == "file_put")
                return as_bool(runtime_call(i32, {first, str_ptr(second), str_len(second)}));
            if (call->callee == "file_replace")
                return as_bool(runtime_call(i32, {str_ptr(first), str_len(first), str_ptr(second), str_len(second)}));

            auto* out_ptr = create_alloca(pty, nullptr, "file.read.ptr");
            auto* out_len = create_alloca(i32, nullptr, "file.read.len");
            runtime_call(builder->getVoidTy(), {first, second, out_ptr, out_len});
            return make_string_slice(builder->CreateLoad(pty, out_ptr), builder->CreateLoad(i32, out_len));
        }

        // read(fn) -> string: whole file as an arena-backed string.
        if (call->callee == "read" && call->args.size() == 1) {
            auto av = generate_expr(call->args[0]);
            if (!av) return nullptr;
            if (!is_string_slice(av->getType())) error("read() requires a string path");
            auto path = builder->CreateExtractValue(av, 0, "read.path");
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "read.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "read.l");
            builder->CreateCall(read_file_func, {path, p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "read.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "read.rl");
            return make_string_slice(rp, rl);
        }

        // write(fn, s) -> bool: write a string to a file; true on success.
        if (call->callee == "write" && call->args.size() == 2) {
            auto pathv = generate_expr(call->args[0]);
            auto datav = generate_expr(call->args[1]);
            if (!pathv || !datav) return nullptr;
            if (!is_string_slice(pathv->getType())) error("write() requires a string path");
            if (!is_string_slice(datav->getType())) error("write() requires a string payload");
            auto ok = builder->CreateCall(write_file_func,
                {builder->CreateExtractValue(pathv, 0, "w.path"),
                 builder->CreateExtractValue(datav, 0, "w.data"),
                 builder->CreateExtractValue(datav, 1, "w.len")}, "w.ok");
            return builder->CreateICmpNE(ok, builder->getInt32(0), "w.bool");
        }

        // input() -> string: one line from stdin (no trailing newline); "" on EOF.
        if (call->callee == "input" && call->args.empty()) {
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "in.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "in.l");
            builder->CreateCall(read_line_func, {p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "in.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "in.rl");
            return make_string_slice(rp, rl);
        }

        // to_int(s) -> int: leading decimal number of a string slice; numeric values
        // are coerced to i32.
        if (call->callee == "to_int" && call->args.size() == 1) {
            auto sv = generate_expr(call->args[0]);
            if (!sv) return nullptr;
            if (is_string_slice(sv->getType())) {
                return builder->CreateCall(to_int_func,
                    {builder->CreateExtractValue(sv, 0, "ti.ptr"),
                     builder->CreateExtractValue(sv, 1, "ti.len")}, "to.int");
            }
            return coerce_numeric(sv,
                expr_type_name(call->args[0]),
                "int");
        }

        // to_float(s) -> float: leading floating-point number of a string slice;
        // numeric values are coerced to f64.
        if (call->callee == "to_float" && call->args.size() == 1) {
            auto sv = generate_expr(call->args[0]);
            if (!sv) return nullptr;
            if (is_string_slice(sv->getType())) {
                return builder->CreateCall(to_float_func,
                    {builder->CreateExtractValue(sv, 0, "tf.ptr"),
                     builder->CreateExtractValue(sv, 1, "tf.len")}, "to.float");
            }
            return coerce_numeric(sv,
                expr_type_name(call->args[0]),
                "float");
        }

        // to_str(int|float|fixed-width) -> string: format a number, matching
        // print's format; i64/u64/f32/enum are handled.
        if (call->callee == "to_str" && call->args.size() == 1) {
            auto nv = generate_expr(call->args[0]);
            if (!nv) return nullptr;
            std::string sn = expr_type_name(call->args[0]);
            // to_str(string) is the identity; f-string interpolation relies on
            // it to pass string-valued segments through unchanged.
            if (sn == "string") return nv;
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "ts.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "ts.l");
            if (sn == "int" || sn == "i32") {
                builder->CreateCall(int_to_str_func, {nv, p_out, l_out});
            } else if (sn == "i8" || sn == "i16") {
                builder->CreateCall(int_to_str_func,
                    {builder->CreateSExt(nv, builder->getInt32Ty(), "conv"), p_out, l_out});
            } else if (sn == "u8" || sn == "u16" || sn == "u32") {
                builder->CreateCall(u64_to_str_func,
                    {builder->CreateZExt(nv, builder->getInt64Ty(), "conv"), p_out, l_out});
            } else if (sn == "i64") {
                builder->CreateCall(i64_to_str_func, {nv, p_out, l_out});
            } else if (sn == "u64") {
                builder->CreateCall(u64_to_str_func, {nv, p_out, l_out});
            } else if (sn == "float" || sn == "f64") {
                builder->CreateCall(double_to_str_func, {nv, p_out, l_out});
            } else if (sn == "f32") {
                builder->CreateCall(double_to_str_func,
                    {builder->CreateFPExt(nv, builder->getDoubleTy(), "conv"), p_out, l_out});
            } else {
                error("to_str() requires a numeric argument");
            }
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "ts.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "ts.rl");
            return make_string_slice(rp, rl);
        }

        // substr(s, start, count) -> string: clamped segment copied to the arena.
        if (call->callee == "substr" && call->args.size() == 3) {
            auto sv = generate_expr(call->args[0]);
            auto stv = generate_expr(call->args[1]);
            auto cnv = generate_expr(call->args[2]);
            if (!sv || !stv || !cnv) return nullptr;
            if (!is_string_slice(sv->getType())) error("substr() requires a string");
            if (!stv->getType()->isIntegerTy(32)) error("substr() requires integer start");
            if (!cnv->getType()->isIntegerTy(32)) error("substr() requires integer count");
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "sb.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "sb.l");
            builder->CreateCall(substr_func,
                {builder->CreateExtractValue(sv, 0, "sb.ptr"),
                 builder->CreateExtractValue(sv, 1, "sb.len"), stv, cnv, p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "sb.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "sb.rl");
            return make_string_slice(rp, rl);
        }

        // split(s, sep) -> string[]: split s on every occurrence of sep
        // (empty parts preserved); an empty sep yields [s].
        if (call->callee == "split" && call->args.size() == 2) {
            auto sv = generate_expr(call->args[0]);
            auto spv = generate_expr(call->args[1]);
            if (!sv || !spv) return nullptr;
            if (!is_string_slice(sv->getType())) error("split() requires a string");
            if (!is_string_slice(spv->getType())) error("split() separator must be a string");
            auto p_out = create_alloca(llvm::PointerType::getUnqual(*context), nullptr, "sp.p");
            auto l_out = create_alloca(builder->getInt32Ty(), nullptr, "sp.l");
            builder->CreateCall(split_func,
                {builder->CreateExtractValue(sv, 0, "sp.ptr"),
                 builder->CreateExtractValue(sv, 1, "sp.len"),
                 builder->CreateExtractValue(spv, 0, "sp.sp"),
                 builder->CreateExtractValue(spv, 1, "sp.slen"),
                 p_out, l_out});
            auto rp = builder->CreateLoad(llvm::PointerType::getUnqual(*context), p_out, "sp.rp");
            auto rl = builder->CreateLoad(builder->getInt32Ty(), l_out, "sp.rl");
            return make_string_array_slice(rp, rl);
        }

        // min(a, b) / max(a, b): int or float comparison via select.
        if ((call->callee == "min" || call->callee == "max") && call->args.size() == 2) {
            bool want_min = call->callee == "min";
            auto a = generate_expr(call->args[0]);
            auto b = generate_expr(call->args[1]);
            if (!a || !b) return nullptr;
            require_numeric(a, call->callee);
            require_numeric(b, call->callee);
            std::string an = expr_type_name(call->args[0]);
            std::string bn = expr_type_name(call->args[1]);
            promote_binop_operands(a, b, an, bn);
            if (a->getType()->isDoubleTy() || a->getType()->isFloatTy()) {
                auto cmp = want_min
                    ? builder->CreateFCmpOLT(a, b, "min.cmp")
                    : builder->CreateFCmpOGT(a, b, "max.cmp");
                return builder->CreateSelect(cmp, a, b, "mm.sel");
            }
            bool is_unsigned = type_is_unsigned(common_numeric_name(an, bn));
            auto cmp = want_min
                ? (is_unsigned ? builder->CreateICmpULT(a, b, "min.cmp")
                               : builder->CreateICmpSLT(a, b, "min.cmp"))
                : (is_unsigned ? builder->CreateICmpUGT(a, b, "max.cmp")
                               : builder->CreateICmpSGT(a, b, "max.cmp"));
            return builder->CreateSelect(cmp, a, b, "mm.sel");
        }

        // abs(n): absolute value for int (select/negate) or float (fabs).
        // Unsigned operands are already non-negative, so abs is the identity.
        if (call->callee == "abs" && call->args.size() == 1) {
            auto av = generate_expr(call->args[0]);
            if (!av) return nullptr;
            std::string tname = expr_type_name(call->args[0]);
            if (is_numeric_type_name(tname) && type_is_unsigned(tname)) return av;
            llvm::Type* ty = av->getType();
            if (ty->isIntegerTy()) {
                auto zero = llvm::ConstantInt::get(ty, 0);
                auto is_neg = builder->CreateICmpSLT(av, zero, "abs.neg");
                auto neg = builder->CreateSub(zero, av, "abs.negval");
                return builder->CreateSelect(is_neg, neg, av, "abs.sel");
            }
            if (ty->isDoubleTy() || ty->isFloatTy()) {
                auto fabs = llvm::Intrinsic::getOrInsertDeclaration(module.get(), llvm::Intrinsic::fabs, {ty});
                return builder->CreateCall(fabs, {av}, "abs.f");
            }
            error("abs() requires an int or float");
        }

        if (auto signature=aevix_task_policy::pool_args(call->callee); !signature.empty()) {
            using A = aevix_task_policy::PoolArg;
            std::vector<size_t> refs;
            for (size_t i=0;i<signature.size();++i)
                if (signature[i]==A::word_ref) refs.push_back(i);
            if(call->args.size()!=signature.size() || call->explicit_ref_args!=refs)
                error(call->callee + " has invalid argument or explicit ref positions");
            auto* ptr=llvm::PointerType::getUnqual(*context);
            auto* i64=builder->getInt64Ty();
            auto* i32=builder->getInt32Ty();
            std::vector<llvm::Value*> args;
            std::vector<llvm::Type*> types;
            for(size_t i=0;i<signature.size();++i) {
                llvm::Value* value=nullptr;
                llvm::Type* type=nullptr;
                const auto* var=dynamic_cast<const Variable*>(call->args[i].get());
                if(signature[i]==A::worker) {
                    if(!var || !scalar_task_functions_.count(var->name))
                        error("ineligible "+call->callee+" worker");
                    type=ptr;
                    value=functions.at(var->name);
                } else if(signature[i]==A::word_ref) {
                    if(!var || expr_type_name(call->args[i])!="i64")
                        error("task result requires i64 variable storage");
                    llvm::Type* storage=nullptr;
                    value=gen_ref_arg_ptr(call->args[i],storage);
                    if(storage!=i64) error("task result requires i64 variable storage");
                    type=ptr;
                } else {
                    type=signature[i]==A::int_value ? i32 : i64;
                    const auto source=expr_type_name(call->args[i]);
                    if(signature[i]==A::int_value ? (source!="int" && source!="i32") : source!="i64")
                        error(call->callee+" argument storage does not match the scalar task signature");
                    value=generate_expr(call->args[i]);
                }
                if(!value || value->getType()!=type) error("invalid scalar task storage");
                args.push_back(value);
                types.push_back(type);
            }
            auto intrinsic=module->getOrInsertFunction("__aevix_"+call->callee,
                llvm::FunctionType::get(i32,types,false));
            return builder->CreateCall(intrinsic,args);
        }

        if (call->callee == "task_pair_i64") {
            if (call->args.size() != 5 || call->explicit_ref_args != std::vector<std::size_t>{3, 4})
                error("task_pair_i64 expects worker, two i64 inputs and two explicit ref outputs");
            const auto* name = dynamic_cast<const Variable*>(call->args[0].get());
            if (!name || !scalar_task_functions_.count(name->name))
                error("ineligible task_pair_i64 worker");
            auto* worker = functions.at(name->name);
            auto* i64 = builder->getInt64Ty();
            auto* i32 = builder->getInt32Ty();
            auto* ptr = llvm::PointerType::getUnqual(*context);
            std::vector<llvm::Value*> args{worker};
            for (size_t i = 1; i <= 2; ++i) {
                auto* value = generate_expr(call->args[i]);
                if (!value || value->getType() != i64 || expr_type_name(call->args[i]) != "i64")
                    error("task_pair_i64 inputs must be i64");
                args.push_back(value);
            }
            for (size_t i = 3; i <= 4; ++i) {
                if (!dynamic_cast<const Variable*>(call->args[i].get()) || expr_type_name(call->args[i]) != "i64")
                    error("task_pair_i64 outputs must be i64 variable storage");
                llvm::Type* storage = nullptr;
                auto* address = gen_ref_arg_ptr(call->args[i], storage);
                if (!address || storage != i64) error("task_pair_i64 output storage must be i64");
                args.push_back(address);
            }
            auto call_pair = module->getOrInsertFunction("__aevix_task_pair_i64",
                llvm::FunctionType::get(i32, {ptr, i64, i64, ptr, ptr}, false));
            return builder->CreateCall(call_pair, args);
        }

        auto it = functions.find(call->callee);
        if (it == functions.end()) error("Unknown function: " + call->callee);
        llvm::Function* func = it->second;
        if (native_functions_.count(call->callee)) {
            if (call->args.size() != func->arg_size())
                error("wrong number of arguments for native function '" + call->callee + "'");
            std::vector<llvm::Value*> arguments;
            for (size_t i = 0; i < call->args.size(); ++i) {
                auto* value = generate_expr(call->args[i]);
                if (!value || value->getType() != func->getArg(i)->getType()) {
                    error("native function '" + call->callee + "' argument " +
                          std::to_string(i + 1) + " has the wrong scalar type");
                }
                arguments.push_back(value);
            }
            auto* result = builder->CreateCall(func, arguments);
            if (func->getReturnType()->isVoidTy()) return nullptr;
            return result;
        }
        std::vector<llvm::Value*> args;
        auto callee_params_it = func_params_.find(call->callee);
        for (std::size_t i = 0; i < call->args.size(); ++i) {
            bool is_ref = false;
            std::string ptn;
            if (callee_params_it != func_params_.end() && i < callee_params_it->second.size()) {
                is_ref = callee_params_it->second[i].is_ref;
                ptn = callee_params_it->second[i].var_type;
            }

            if (is_ref) {
                llvm::Type* actual_storage = nullptr;
                auto addr = gen_ref_arg_ptr(call->args[i], actual_storage);
                if (!addr) return nullptr;
                // Opaque pointers cannot encode the pointee's width/shape.
                // Guard it even when the backend is invoked without sema.
                if (actual_storage != signature_type_for(ptn, "ref argument")) {
                    error("ref argument has incompatible storage for '" + ptn + "'");
                }
                args.push_back(addr);
                continue;
            }

            llvm::Value* v = nullptr;
            if (i < func->arg_size() && !ptn.empty()) {
                // Reject clear scalar/enum mismatches up front so the reported
                // error names the offending argument (array/slice coercions are
                // left to coerce_expr_to, which handles fixed↔slice moves).
                const std::string an = expr_type_name(call->args[i]);
                // Sema allows an in-range literal to acquire the narrow
                // parameter type. Keep the same bounds when codegen runs
                // directly, and don't permit narrowing a nonliteral.
                bool narrow_literal_fits = false;
                if (ptn == "i8" || ptn == "u8" || ptn == "i16" || ptn == "u16") {
                    const Expr* operand = call->args[i].get();
                    const auto* neg = dynamic_cast<const Neg*>(operand);
                    if (neg) operand = neg->value.get();
                    if (const auto* n = dynamic_cast<const Number*>(operand)) {
                        const int bits = type_width_bits(ptn);
                        const bool is_unsigned = ptn[0] == 'u';
                        const auto bound = (1ULL << (is_unsigned ? bits : bits - 1));
                        narrow_literal_fits = (!neg || !is_unsigned) &&
                            n->value <= bound - (neg ? 0 : 1);
                    }
                }
                if (!an.empty() && an != ptn && an.find('[') == std::string::npos
                    && !narrow_literal_fits && !can_implicit_coerce(an, ptn)) {
                    llvm::Type* param_ty = func->getArg(i)->getType();
                    std::string got = llvm_type_name(llvm_type_from_name(an));
                    error("Argument " + std::to_string(i + 1) + " of '" + call->callee
                          + "' expects " + llvm_type_name(param_ty) + ", got " + got);
                }
                // Coerce the argument to the declared parameter type name:
                // literal integers materialise at the right width, array
                // literals become slices in the arena, numeric widening and
                // fixed↔slice conversions all route through coerce_expr_to.
                v = coerce_expr_to(call->args[i], ptn);
                if (!v) return nullptr;
                llvm::Type* param_ty = func->getArg(i)->getType();
                if (is_slice_ty(param_ty)) {
                    if (!is_slice_ty(v->getType())) {
                        error("Cannot pass " + lltype_to_name(v->getType()) + " to open array parameter of '" + call->callee + "'");
                    }
                } else if (v->getType() != param_ty) {
                    error("Argument " + std::to_string(i + 1) + " of '" + call->callee + "' expects " + llvm_type_name(param_ty) + ", got " + llvm_type_name(v->getType()));
                }
            } else {
                v = generate_expr(call->args[i]);
                if (!v) return nullptr;
            }
            args.push_back(v);
        }
        if (func->getReturnType()->isVoidTy()) {
            builder->CreateCall(func, args);
            return nullptr;
        }
        return builder->CreateCall(sos_context_target(*call, func), args, "calltmp");
    }
    if (auto add = std::dynamic_pointer_cast<Add>(expr)) {
        auto left = generate_expr(add->left);
        auto right = generate_expr(add->right);
        if (!left || !right) return nullptr;
        if (is_string_slice(left->getType()) || is_string_slice(right->getType())) {
            if (!is_string_slice(left->getType()) || !is_string_slice(right->getType())) {
                error("Operator + on a string requires both operands to be strings");
            }
            return gen_string_concat(left, right);
        }
        require_numeric(left, "+");
        require_numeric(right, "+");
        promote_binop_operands(left, right, expr_type_name(add->left), expr_type_name(add->right));
        if (left->getType()->isDoubleTy() || left->getType()->isFloatTy()) {
            return builder->CreateFAdd(left, right, "addtmp");
        }
        return builder->CreateAdd(left, right, "addtmp");
    }
    if (auto sub = std::dynamic_pointer_cast<Sub>(expr)) {
        auto left = generate_expr(sub->left);
        auto right = generate_expr(sub->right);
        if (!left || !right) return nullptr;
        require_numeric(left, "-");
        require_numeric(right, "-");
        promote_binop_operands(left, right, expr_type_name(sub->left), expr_type_name(sub->right));
        if (left->getType()->isDoubleTy() || left->getType()->isFloatTy()) {
            return builder->CreateFSub(left, right, "subtmp");
        }
        return builder->CreateSub(left, right, "subtmp");
    }
    if (auto mul = std::dynamic_pointer_cast<Mul>(expr)) {
        auto left = generate_expr(mul->left);
        auto right = generate_expr(mul->right);
        if (!left || !right) return nullptr;
        require_numeric(left, "*");
        require_numeric(right, "*");
        promote_binop_operands(left, right, expr_type_name(mul->left), expr_type_name(mul->right));
        if (left->getType()->isDoubleTy() || left->getType()->isFloatTy()) {
            return builder->CreateFMul(left, right, "multmp");
        }
        return builder->CreateMul(left, right, "multmp");
    }
    if (auto div = std::dynamic_pointer_cast<Div>(expr)) {
        auto left = generate_expr(div->left);
        auto right = generate_expr(div->right);
        if (!left || !right) return nullptr;
        require_numeric(left, "/");
        require_numeric(right, "/");
        std::string dn = common_numeric_name(expr_type_name(div->left), expr_type_name(div->right));
        promote_binop_operands(left, right, expr_type_name(div->left), expr_type_name(div->right));
        if (left->getType()->isDoubleTy() || left->getType()->isFloatTy()) {
            return builder->CreateFDiv(left, right, "divtmp");
        }
        return checked_integer_divrem(*builder, left, right, type_is_unsigned(dn), false, "divtmp");
    }
    if (auto mod = std::dynamic_pointer_cast<Mod>(expr)) {
        auto left = generate_expr(mod->left);
        auto right = generate_expr(mod->right);
        if (!left || !right) return nullptr;
        require_numeric(left, "%");
        require_numeric(right, "%");
        std::string dn = common_numeric_name(expr_type_name(mod->left), expr_type_name(mod->right));
        promote_binop_operands(left, right, expr_type_name(mod->left), expr_type_name(mod->right));
        if (left->getType()->isDoubleTy() || left->getType()->isFloatTy()) {
            return builder->CreateFRem(left, right, "modtmp");
        }
        return checked_integer_divrem(*builder, left, right, type_is_unsigned(dn), true, "modtmp");
    }
    if (auto neg = std::dynamic_pointer_cast<Neg>(expr)) {
        auto val = generate_expr(neg->value);
        if (!val) return nullptr;
        require_numeric(val, "unary -");
        if (val->getType()->isFloatingPointTy()) return builder->CreateFNeg(val, "negtmp");
        return builder->CreateNeg(val, "negtmp");
    }
    if (auto cmp = std::dynamic_pointer_cast<CmpOp>(expr)) {
        if (payload_layouts_.count(expr_type_name(cmp->left)) || payload_layouts_.count(expr_type_name(cmp->right)))
            error("Compare enum payloads through match");
        auto left = generate_expr(cmp->left);
        auto right = generate_expr(cmp->right);
        if (!left || !right) return nullptr;
        if (is_string_slice(left->getType()) || is_string_slice(right->getType())) {
            if (!is_string_slice(left->getType()) || !is_string_slice(right->getType())) {
                error("Comparison operands must be both strings");
            }
            if (cmp->op != "==" && cmp->op != "!=") error("Strings support only == and != comparison");
            auto lp = builder->CreateExtractValue(left, 0, "cmp.lp");
            auto llen = builder->CreateExtractValue(left, 1, "cmp.llen");
            auto rp = builder->CreateExtractValue(right, 0, "cmp.rp");
            auto rlen = builder->CreateExtractValue(right, 1, "cmp.rlen");
            auto eq = builder->CreateCall(str_eq_func, {lp, llen, rp, rlen}, "cmpeq");
            if (cmp->op == "==") return eq;
            return builder->CreateXor(eq, builder->getInt1(true), "cmpne");
        }
        bool both_numeric = is_numeric(left->getType()) && is_numeric(right->getType());
        bool both_bool = left->getType()->isIntegerTy(1) && right->getType()->isIntegerTy(1);
        if (!both_numeric && !both_bool) error("Comparison operands must be both numeric or both bool");
        std::string lname = expr_type_name(cmp->left);
        std::string rname = expr_type_name(cmp->right);
        if (is_int_type_name(lname) && is_int_type_name(rname) &&
            type_is_unsigned(lname) != type_is_unsigned(rname)) {
            // A signed wider type represents the full mathematical range of
            // both inputs, including U64_MAX and negative signed operands.
            const auto width = static_cast<unsigned>(std::max(type_width_bits(lname), type_width_bits(rname)) + 1);
            auto* wider = llvm::IntegerType::get(*context, width);
            left = builder->CreateIntCast(left, wider, !type_is_unsigned(lname), "cmp.wide.left");
            right = builder->CreateIntCast(right, wider, !type_is_unsigned(rname), "cmp.wide.right");
            return generate_icmp(cmp->op, left, right, false);
        }
        promote_binop_operands(left, right, lname, rname);
        if (left->getType()->isDoubleTy() || left->getType()->isFloatTy()) {
            return generate_fcmp(cmp->op, left, right);
        }
        bool is_unsigned = both_numeric && type_is_unsigned(common_numeric_name(lname, rname));
        return generate_icmp(cmp->op, left, right, is_unsigned);
    }
    if (auto not_ = std::dynamic_pointer_cast<Not>(expr)) {
        auto val = generate_expr(not_->value);
        if (!val) return nullptr;
        require_bool(val, "!");
        return builder->CreateXor(val, builder->getInt1(true), "nottmp");
    }
    if (auto and_ = std::dynamic_pointer_cast<And>(expr)) return generate_logical_and(*and_);
    if (auto or_ = std::dynamic_pointer_cast<Or>(expr)) return generate_logical_or(*or_);
    if (auto prop = std::dynamic_pointer_cast<Propagate>(expr)) {
        const auto nominal = expr_type_name(prop->operand);
        const auto returned = return_name_stack.empty() ? "" : return_name_stack.back();
        const auto src = payload_layouts_.find(nominal), dst = payload_layouts_.find(returned);
        if (src == payload_layouts_.end() || dst == payload_layouts_.end() ||
            !aevix_builtin_sum::is_kind(nominal, "Result") ||
            !aevix_builtin_sum::is_kind(returned, "Result") ||
            src->second.types.size() != 2 || dst->second.types.size() != 2 ||
            src->second.types[1] != dst->second.types[1])
            error("Invalid Result propagation");
        // Evaluate the source where it appeared, never before a short-circuit
        // or out of a selected match arm. Copy only the relevant payload.
        auto* result = generate_expr(prop->operand);
        if (!result || result->getType() != src->second.ir) error("Wrong Result operand type");
        auto* fn = builder->GetInsertBlock()->getParent();
        auto* success = llvm::BasicBlock::Create(*context, "result.ok", fn);
        auto* failure = llvm::BasicBlock::Create(*context, "result.err", fn);
        auto* invalid = llvm::BasicBlock::Create(*context, "result.invalid", fn);
        auto* tag = builder->CreateExtractValue(result, 0, "result.tag");
        auto* select = builder->CreateSwitch(tag, invalid, 2);
        select->addCase(builder->getInt32(0), success);
        select->addCase(builder->getInt32(1), failure);
        builder->SetInsertPoint(invalid);
        builder->CreateCall(exit_func, {builder->getInt32(1)});
        builder->CreateUnreachable();
        builder->SetInsertPoint(failure);
        auto* err = builder->CreateExtractValue(result, src->second.slots[1], "result.error");
        llvm::Value* early = llvm::Constant::getNullValue(dst->second.ir);
        early = builder->CreateInsertValue(early, builder->getInt32(1), 0);
        early = builder->CreateInsertValue(early, err, dst->second.slots[1]);
        emit_scope_exit(0);
        builder->CreateRet(early);
        builder->SetInsertPoint(success);
        return builder->CreateExtractValue(result, src->second.slots[0], "result.value");
    }
    if (auto mx = std::dynamic_pointer_cast<MatchExpr>(expr)) return generate_match_expr(*mx);

    return nullptr;
}

llvm::Value* CodeGenerator::generate_logical_and(const And& and_) {
    auto lhs = generate_expr(and_.left);
    if (!lhs) return nullptr;
    require_bool(lhs, "&&");

    auto current = builder->GetInsertBlock();
    llvm::Function* func = current->getParent();
    auto rhs_block = llvm::BasicBlock::Create(*context, "and.rhs", func);
    auto merge_block = llvm::BasicBlock::Create(*context, "and.merge");

    builder->CreateCondBr(lhs, rhs_block, merge_block);
    builder->SetInsertPoint(rhs_block);
    auto rhs = generate_expr(and_.right);
    if (!rhs) return nullptr;
    require_bool(rhs, "&&");
    llvm::BasicBlock* rhs_pred = builder->GetInsertBlock();
    if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(merge_block);

    func->insert(func->end(), merge_block);
    builder->SetInsertPoint(merge_block);
    llvm::PHINode* phi = builder->CreatePHI(builder->getInt1Ty(), 2, "andtmp");
    phi->addIncoming(builder->getFalse(), current);
    phi->addIncoming(rhs, rhs_pred);
    return phi;
}

llvm::Value* CodeGenerator::generate_logical_or(const Or& or_) {
    auto lhs = generate_expr(or_.left);
    if (!lhs) return nullptr;
    require_bool(lhs, "||");

    auto current = builder->GetInsertBlock();
    llvm::Function* func = current->getParent();
    auto rhs_block = llvm::BasicBlock::Create(*context, "or.rhs", func);
    auto merge_block = llvm::BasicBlock::Create(*context, "or.merge");

    builder->CreateCondBr(lhs, merge_block, rhs_block);
    builder->SetInsertPoint(rhs_block);
    auto rhs = generate_expr(or_.right);
    if (!rhs) return nullptr;
    require_bool(rhs, "||");
    llvm::BasicBlock* rhs_pred = builder->GetInsertBlock();
    if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(merge_block);

    func->insert(func->end(), merge_block);
    builder->SetInsertPoint(merge_block);
    llvm::PHINode* phi = builder->CreatePHI(builder->getInt1Ty(), 2, "ortmp");
    phi->addIncoming(builder->getTrue(), current);
    phi->addIncoming(rhs, rhs_pred);
    return phi;
}

llvm::Value* CodeGenerator::generate_icmp(const std::string& op, llvm::Value* left, llvm::Value* right) {
    return generate_icmp(op, left, right, false);
}

llvm::Value* CodeGenerator::generate_icmp(const std::string& op, llvm::Value* left, llvm::Value* right, bool is_unsigned) {
    if (op == "==") return builder->CreateICmpEQ(left, right, "cmptmp");
    if (op == "!=") return builder->CreateICmpNE(left, right, "cmptmp");
    if (is_unsigned) {
        if (op == "<")  return builder->CreateICmpULT(left, right, "cmptmp");
        if (op == ">")  return builder->CreateICmpUGT(left, right, "cmptmp");
        if (op == "<=") return builder->CreateICmpULE(left, right, "cmptmp");
        if (op == ">=") return builder->CreateICmpUGE(left, right, "cmptmp");
    } else {
        if (op == "<")  return builder->CreateICmpSLT(left, right, "cmptmp");
        if (op == ">")  return builder->CreateICmpSGT(left, right, "cmptmp");
        if (op == "<=") return builder->CreateICmpSLE(left, right, "cmptmp");
        if (op == ">=") return builder->CreateICmpSGE(left, right, "cmptmp");
    }
    error("Unknown icmp operator: " + op);
}

llvm::Value* CodeGenerator::generate_fcmp(const std::string& op, llvm::Value* left, llvm::Value* right) {
    if (op == "==") return builder->CreateFCmpOEQ(left, right, "cmptmp");
    if (op == "!=") return builder->CreateFCmpONE(left, right, "cmptmp");
    if (op == "<")  return builder->CreateFCmpOLT(left, right, "cmptmp");
    if (op == ">")  return builder->CreateFCmpOGT(left, right, "cmptmp");
    if (op == "<=") return builder->CreateFCmpOLE(left, right, "cmptmp");
    if (op == ">=") return builder->CreateFCmpOGE(left, right, "cmptmp");
    error("Unknown fcmp operator: " + op);
}

// ============================================================================
// Statements: Declarations, IO, Control Flow, Assignments
// ============================================================================

void CodeGenerator::generate_let(const Let& let) {
    if (!let.var_type.empty()) {
        std::string base;
        int arr_size = -1;
        if (!parse_type(let.var_type, base, arr_size)) error("Unknown type: " + let.var_type);

        if (arr_size == 0 || is_slice_dest(let.var_type)) {
            // Open array let: let arr: int[] = <array literal | slice value>
            llvm::StructType* st = llvm::cast<llvm::StructType>(llvm_type_from_name(let.var_type));
            llvm::Value* val = coerce_expr_to(let.value, let.var_type);
            if (!val) return;
            auto alloc = let_slot(st, let.name);
            builder->CreateStore(val, alloc);
            named_values.back()[let.name] = alloc;
            named_types.back()[let.name] = st;
            var_type_names_.back()[let.name] = let.var_type;
            register_open_array(let.name, slice_elem_type(st));
            // A plain "string" stores i8 chars; a "string[]" slice stores strings.
            std::string sb_ = base == "string" ? "i8" : base;
            open_array_elem_type_names[let.name] = sb_;
            open_epochs[let.name] = epoch_depth();
            return;
        }

        // Fixed array or scalar: coerce the value to the declared type.
        llvm::Value* val = coerce_expr_to(let.value, let.var_type);
        if (!val) return;
        llvm::Type* declared = arr_size == -1
            ? llvm_type_from_name(base)
            : llvm_type_from_name(let.var_type);
        auto alloc = let_slot(declared, let.name);
        builder->CreateStore(val, alloc);
        if (arr_size > 0) {
            // Declared fixed arrays are not open arrays.
            define_var(let.name, alloc, declared, let.var_type);
            return;
        }
        var_type_names_.back()[let.name] = base;
        define_var(let.name, alloc, declared, base);
        return;
    }

    // Inference: let x = <expr> at the expression's semantic type.
    llvm::Value* val = generate_expr(let.value);
    if (!val) return;
    llvm::Type* ty = val->getType();
    std::string tname = expr_type_name(let.value);
    if (tname.empty()) tname = lltype_to_name(ty);

    if (is_slice_ty(ty)) {
        // Inference: let a = <slice expr>  (new / int[] call) → open array var
        auto alloc = let_slot(ty, let.name);
        builder->CreateStore(val, alloc);
        named_values.back()[let.name] = alloc;
        named_types.back()[let.name] = ty;
        var_type_names_.back()[let.name] = tname;
        llvm::StructType* st = llvm::cast<llvm::StructType>(ty);
        std::string sbase = slice_bases[st];
        std::string elem_name =
            sbase == "string" ? "i8" : (sbase == "string[]" ? "string" : sbase);
        open_array_elem_type_names[let.name] = elem_name;
        register_open_array(let.name, slice_elem_type(st));
        open_epochs[let.name] = epoch_depth();
        return;
    }

    auto alloc = let_slot(ty, let.name);
    builder->CreateStore(val, alloc);
    define_var(let.name, alloc, ty, tname);
}

llvm::Value* CodeGenerator::apply_compound(llvm::Value* old, llvm::Value* rhs,
                                           const std::string& op, llvm::Type* target_ty,
                                           const std::string& target_name,
                                           const std::string& rhs_name,
                                           const std::string& ctx, bool is_unsigned) {
    if (!is_numeric(target_ty)) {
        error("Operator '" + op + "' requires a numeric target (" + ctx + ")");
    }
    std::string tn = target_name.empty() ? lltype_to_name(target_ty) : target_name;
    if (is_unsigned) {
        // Recover the unsigned spelling before coercing the RHS; the LLVM
        // type alone cannot tell signed from unsigned.
        if (target_ty->isIntegerTy(8)) tn = "u8";
        else if (target_ty->isIntegerTy(16)) tn = "u16";
        else if (target_ty->isIntegerTy(32)) tn = "u32";
        else if (target_ty->isIntegerTy(64)) tn = "u64";
    }
    std::string rn = rhs_name.empty() ? lltype_to_name(rhs->getType()) : rhs_name;
    if (rn != tn && !can_implicit_coerce(rn, tn))
        error("Cannot convert " + rn + " to " + tn + " in operator '" + op + "' (" + ctx + ")");
    rhs = coerce_numeric(rhs, rn, tn);
    bool is_fp = is_float_type_name(tn);
    if (op == "+=") {
        return is_fp ? builder->CreateFAdd(old, rhs, "cmp.add")
                     : builder->CreateAdd(old, rhs, "cmp.add");
    }
    if (op == "-=") {
        return is_fp ? builder->CreateFSub(old, rhs, "cmp.sub")
                     : builder->CreateSub(old, rhs, "cmp.sub");
    }
    if (op == "*=") {
        return is_fp ? builder->CreateFMul(old, rhs, "cmp.mul")
                     : builder->CreateMul(old, rhs, "cmp.mul");
    }
    if (op == "/=") {
        if (is_fp) return builder->CreateFDiv(old, rhs, "cmp.div");
        return checked_integer_divrem(*builder, old, rhs, is_unsigned, false, "cmp.div");
    }
    error("Unknown assignment operator '" + op + "'");
}

/**
 * Epoch depth at which the arena memory behind a slice or string value was
 * bound, or -1 when the value can never be freed.
 *
 * A string literal is a module-level constant, so its origin is -1. For a
 * variable, index or field access the origin is the depth the root variable
 * was declared at: sema already forbids storing memory from a deeper epoch
 * into it, so what it holds is safe at that depth. Everything else (new,
 * array literals, concat, calls) allocates right now, at the current depth.
 */
int CodeGenerator::slice_value_origin(const std::shared_ptr<Expr>& e) {
    if (!e) return epoch_depth();
    if (dynamic_cast<String*>(e.get())) return -1;
    if (const auto* match = dynamic_cast<const MatchExpr*>(e.get())) {
        // Only a result arm can contribute storage to the joined value.
        // Match selectors and patterns are evaluated, not returned.
        int origin = -1;
        for (const auto& arm : match->cases)
            origin = std::max(origin, slice_value_origin(arm.body));
        if (match->default_body)
            origin = std::max(origin, slice_value_origin(match->default_body));
        return origin;
    }
    const Expr* root = e.get();
    while (true) {
        if (auto* v = dynamic_cast<const Variable*>(root)) {
            auto it = open_epochs.find(v->name);
            return it != open_epochs.end() ? it->second : 0;
        }
        if (auto* ix = dynamic_cast<const Index*>(root)) { root = ix->object.get(); continue; }
        if (auto* ma = dynamic_cast<const MemberAccess*>(root)) { root = ma->object.get(); continue; }
        break;
    }
    return epoch_depth();
}

void CodeGenerator::generate_assign(const Assign& a) {
    if (auto ix = std::dynamic_pointer_cast<Index>(a.name)) {
        llvm::Type* elem_ty = nullptr;
        llvm::Value* ptr = gen_index_ptr(*ix, elem_ty);
        llvm::Value* val = nullptr;
        if (a.op == "=") {
            val = generate_expr(a.value);
            if (!val) return;
            if (elem_ty->isDoubleTy() && val->getType()->isIntegerTy(32)) {
                val = builder->CreateSIToFP(val, builder->getDoubleTy(), "cast");
            } else if (elem_ty->isArrayTy()) {
                error("Cannot assign an array to a single array element");
            } else if (elem_ty != val->getType()) {
                error("Type mismatch for indexed assignment");
            }
        } else {
            auto old = builder->CreateLoad(elem_ty, ptr, "cmp.old");
            auto rhs = generate_expr(a.value);
            if (!rhs) return;
            std::string elem_name = index_elem_type_name(expr_type_name(ix->object));
            bool ui = is_numeric_type_name(elem_name) && type_is_unsigned(elem_name);
            val = apply_compound(old, rhs, a.op, elem_ty, elem_name,
                                 expr_type_name(a.value), "indexed assignment", ui);
        }
        builder->CreateStore(val, ptr);
        return;
    }

    if (auto ma = std::dynamic_pointer_cast<MemberAccess>(a.name)) {
        llvm::Type* fty = nullptr;
        llvm::Value* ptr = gen_member_ptr_inner(*ma, fty);
        llvm::Value* val = nullptr;
        if (a.op == "=") {
            val = generate_expr(a.value);
            if (!val) return;
            if (fty->isDoubleTy() && val->getType()->isIntegerTy(32)) {
                val = builder->CreateSIToFP(val, builder->getDoubleTy(), "cast");
            } else if (is_slice_ty(fty)) {
                val = coerce_to_slice(val, llvm::cast<llvm::StructType>(fty),
                    "Type mismatch for field assignment");
            } else if (fty != val->getType()) {
                error("Type mismatch for field assignment");
            }
        } else {
            auto old = builder->CreateLoad(fty, ptr, "cmp.old");
            auto rhs = generate_expr(a.value);
            if (!rhs) return;
            std::string fname;
            auto sit = field_type_names_.find(base_type_of(expr_type_name(ma->object)));
            if (sit != field_type_names_.end()) {
                auto fit = sit->second.find(ma->member);
                if (fit != sit->second.end()) fname = fit->second;
            }
            bool ui = is_numeric_type_name(fname) && type_is_unsigned(fname);
            val = apply_compound(old, rhs, a.op, fty, fname,
                                 expr_type_name(a.value), "field assignment", ui);
        }
        builder->CreateStore(val, ptr);
        return;
    }

    auto var = std::dynamic_pointer_cast<Variable>(a.name);
    if (!var) error("Invalid assignment target");

    llvm::Type* ty = nullptr;
    llvm::Value* alloc = lookup_var(var->name, ty);
    if (!alloc) error("Cannot assign to unknown variable: " + var->name);

    if (is_ref_var(var->name)) {
            // Write through a ref parameter: load the caller's address
            // and target that storage directly instead of the local slot.
            alloc = builder->CreateLoad(builder->getPtrTy(), alloc, var->name + ".ref");
        }

    if (a.op != "=") {
        if (is_slice_ty(ty)) {
            error("Operator '" + a.op + "' cannot be used on a slice (open array)");
        }
        auto old = builder->CreateLoad(ty, alloc, "cmp.old");
        auto rhs = generate_expr(a.value);
        if (!rhs) return;
        std::string vname = lookup_var_type_name(var->name);
        bool ui = type_is_unsigned(vname);
        llvm::Value* val = apply_compound(old, rhs, a.op, ty, vname,
                                          expr_type_name(a.value),
                                          "assignment to '" + var->name + "'", ui);
        builder->CreateStore(val, alloc);
        return;
    }

    llvm::Value* val = generate_expr(a.value);
    if (!val) return;

    llvm::Type* val_ty = val->getType();
    if (is_slice_ty(ty)) {
        // Assigning a slice: the value's memory must not be freed while the
        // target still points at it, so the target has to live at least as
        // deep as the epoch the value was bound in. Keyed on the value's
        // origin rather than the current depth: a string literal is a global
        // constant and needs no epoch at all, so storing one into an outer
        // variable from inside an epoch is fine.
        int origin = slice_value_origin(a.value);
        if (origin > open_epochs[var->name]) {
            error("Cannot move an arena slice out of its epoch: assignment to '" + var->name + "'");
        }
        if (val_ty != ty) {
            if (val_ty->isArrayTy()) {
                val = coerce_to_slice(val, llvm::cast<llvm::StructType>(ty),
                    "Type mismatch for '" + var->name + "': cannot assign " + llvm_type_name(val_ty) + " to " + llvm_type_name(ty));
            } else {
                error("Type mismatch for '" + var->name + "': cannot assign " + llvm_type_name(val_ty) + " to " + llvm_type_name(ty));
            }
        }
        builder->CreateStore(val, alloc);
        return;
    }
    if (ty->isDoubleTy() && val_ty->isIntegerTy(32)) {
        val = builder->CreateSIToFP(val, builder->getDoubleTy(), "cast");
    } else if (ty != val_ty) {
        error("Type mismatch for '" + var->name + "': cannot assign " + llvm_type_name(val_ty) + " to " + llvm_type_name(ty));
    }

    builder->CreateStore(val, alloc);
}

void CodeGenerator::emit_prefetch(llvm::Value* ptr) {
    // Never inside a loop body: the call would block vectorization, and a
    // sequential stream is already covered by the hardware prefetcher.
    if (!prefetch_func || !ptr || hot_depth_ == 0 || loop_depth_ > 0) return;
    // @llvm.prefetch(ptr, rw=0(read), locality=3(L1), cache_type=1(data))
    builder->CreateCall(prefetch_func, {
        ptr,
        builder->getInt32(0),  // read
        builder->getInt32(3),  // L1 locality
        builder->getInt32(1)   // data cache
    });
}

/**
 * Create a stack slot for a local. Static slots are moved to the function
 * entry block: a slot left inside a loop body would be reserved again on every
 * iteration (slots live until the function returns), so a long-running loop
 * would grow the stack without bound.
 */
llvm::Value* CodeGenerator::create_alloca(llvm::Type* ty, llvm::Value* array_size,
                                          const llvm::Twine& name) {
    llvm::AllocaInst* ai = builder->CreateAlloca(ty, array_size, name);
    // A dynamic size would have to stay at its original position, but every
    // call site passes a constant (null) size today.
    if (!array_size) {
        llvm::BasicBlock& entry = ai->getFunction()->getEntryBlock();
        if (ai->getParent() != &entry && !entry.empty())
            ai->moveBefore(entry, entry.begin());
    }
    return ai;
}

llvm::Value* CodeGenerator::hot_alloca(llvm::Type* ty, llvm::Value* array_size, const llvm::Twine& name) {
    llvm::Value* ai = create_alloca(ty, array_size, name);
    if (hot_depth_ > 0) {
        // 64-byte alignment = cache line boundary
        llvm::cast<llvm::AllocaInst>(ai)->setAlignment(llvm::Align(64));
    }
    return ai;
}

/**
 * Storage for a `let`. A declaration at file scope is visible from every
 * function body, so it must be a module-level global: an alloca created while
 * emitting main would be referenced from other functions, and LLVM rejects a
 * value that is defined in one function and used in another. The initializer
 * is still stored at the declaration's position in main, so declaration order
 * and side effects of the initializer expression are preserved.
 */
llvm::Value* CodeGenerator::let_slot(llvm::Type* ty, const llvm::Twine& name) {
    auto* cur = builder->GetInsertBlock();
    bool file_scope = cur && cur->getParent() == main_func && named_values.size() == 1;
    if (file_scope) {
        auto* gv = new llvm::GlobalVariable(*module, ty, false,
                                            llvm::GlobalValue::InternalLinkage,
                                            llvm::Constant::getNullValue(ty), name);
        if (hot_depth_ > 0) gv->setAlignment(llvm::Align(64));
        return gv;
    }
    return hot_alloca(ty, nullptr, name);
}

void CodeGenerator::attach_hot_loop_metadata(llvm::Instruction* br, bool force) {
    if (!br) return;
    if (!force && hot_depth_ == 0) {
        if (sos_report_) ++sos_summary_.loop_hints_withheld;
        return;
    }
    // Build !llvm.loop metadata that enables vectorization and unrolling.
    auto* ctx = &*context;
    llvm::Metadata* loop_id_args[] = {
        llvm::MDNode::getDistinct(*ctx, {}),
        llvm::MDString::get(*ctx, "llvm.loop.vectorize.enable"),
        llvm::ConstantAsMetadata::get(llvm::ConstantInt::getTrue(
            llvm::Type::getInt1Ty(*ctx))),
        llvm::MDString::get(*ctx, "llvm.loop.vectorize.width"),
        llvm::ConstantAsMetadata::get(llvm::ConstantInt::get(
            llvm::Type::getInt32Ty(*ctx), 4)),
        llvm::MDString::get(*ctx, "llvm.loop.unroll.count"),
        llvm::ConstantAsMetadata::get(llvm::ConstantInt::get(
            llvm::Type::getInt32Ty(*ctx), 4)),
    };
    llvm::MDNode* loop_id = llvm::MDNode::getDistinct(*ctx, loop_id_args);
    // First operand is a self-reference.
    loop_id->replaceOperandWith(0, loop_id);
    if (sos_report_ && force && hot_depth_ == 0) ++sos_summary_.loop_hints_injected;
    br->setMetadata(llvm::LLVMContext::MD_loop, loop_id);
}

void CodeGenerator::generate_hot(const Hot& hot) {
    hot_depth_++;
    // Mark the enclosing function with the LLVM "hot" attribute so the
    // optimizer applies aggressive inlining, unrolling and vectorization.
    if (auto* fn = builder->GetInsertBlock()->getParent()) {
        fn->addFnAttr(llvm::Attribute::Hot);
    }
    cleanup_frames_.emplace_back();
    for (const auto& stmt : hot.body) generate_stmt(stmt);
    finish_cleanup_frame();
    hot_depth_--;
}

void CodeGenerator::emit_scope_exit(std::size_t kept) {
    // Coalesce epoch restores only when no deferred call can observe them
    // in between. Restoring an outer checkpoint removes all inner frames.
    llvm::Value* restore = nullptr;
    for (std::size_t i = cleanup_frames_.size(); i > kept; --i) {
        const auto& frame = cleanup_frames_[i - 1];
        if (!frame.actions.empty()) {
            if (restore) builder->CreateCall(epoch_end_func, {restore});
            restore = nullptr;
            for (auto call = frame.actions.rbegin(); call != frame.actions.rend(); ++call) {
                builder->CreateCall(call->function, call->args);
            }
        }
        if (frame.epoch_token) restore = frame.epoch_token;
    }
    if (restore) builder->CreateCall(epoch_end_func, {restore});
}

void CodeGenerator::finish_cleanup_frame() {
    if (!block_has_terminator(builder->GetInsertBlock())) {
        emit_scope_exit(cleanup_frames_.size() - 1);
    }
    cleanup_frames_.pop_back();
}

void CodeGenerator::generate_defer(const Call& call) {
    // Only the arguments are evaluated now. SSA values dominate each exit
    // emitted inside this lexical frame, including exits from nested blocks.
    if (call.callee == "file_close") {
        auto* i32 = builder->getInt32Ty();
        auto close = module->getOrInsertFunction("__aevix_file_close",
                                                llvm::FunctionType::get(i32, {i32}, false));
        auto* handle = coerce_expr_to(call.args.at(0), "int");
        if (!handle) error("defer file_close requires a handle");
        cleanup_frames_.back().actions.push_back({close, {handle}});
        return;
    }
    auto function = functions.find(call.callee);
    auto params = func_params_.find(call.callee);
    if (function == functions.end() || params == func_params_.end() ||
        !function->second->getReturnType()->isVoidTy() ||
        params->second.size() != call.args.size()) {
        error("defer requires a declared void function or file_close");
    }
    std::vector<llvm::Value*> captured;
    for (std::size_t i = 0; i < call.args.size(); ++i) {
        const auto& param = params->second[i];
        auto* type = function->second->getArg(i)->getType();
        if (param.is_ref || !(type->isIntegerTy() || type->isFloatingPointTy())) {
            error("defer parameters must be numeric or bool and passed by value");
        }
        auto* arg = coerce_expr_to(call.args[i], param.var_type);
        if (!arg || arg->getType() != type) error("invalid defer argument");
        captured.push_back(arg);
    }
    cleanup_frames_.back().actions.push_back({function->second, std::move(captured)});
}

void CodeGenerator::generate_epoch(const Epoch& ep) {
    auto save = builder->CreateCall(epoch_begin_func, {}, "epoch.save");
    epoch_tokens.push_back(save);
    cleanup_frames_.push_back({save, {}});
    const New* scratch = sos_mode_ && loop_depth_ > 0 ? reusable_epoch_scratch(ep) : nullptr;
    if (sos_report_ && loop_depth_ > 0 && !scratch) ++sos_summary_.scratch_not_proven;
    if (scratch) {
        // Slice metadata is partly keyed by spelling rather than storage slot.
        // Leave shadowing on the standard allocation path until it is scoped.
        llvm::Type* outer_type = nullptr;
        if (lookup_var(ep.body.front()->let.name, outer_type)) {
            scratch = nullptr;
            if (sos_report_) ++sos_summary_.scratch_shadowed;
        }
    }
    push_scope();
    for (size_t i = 0; i < ep.body.size(); ++i) {
        const auto* outer_scratch = reusable_epoch_scratch_;
        reusable_epoch_scratch_ = i == 0 ? scratch : nullptr;
        generate_stmt(ep.body[i]);
        reusable_epoch_scratch_ = outer_scratch;
    }
    finish_cleanup_frame();
    pop_scope();
    epoch_tokens.pop_back();
}

void CodeGenerator::generate_print(const Print& print) {
    llvm::FunctionType* printf_ft = llvm::FunctionType::get(builder->getInt32Ty(), llvm::PointerType::getUnqual(*context), true);
    auto printf_func = module->getOrInsertFunction("printf", printf_ft);
    size_t n = print.args.size();
    for (size_t i = 0; i < n; ++i) {
        if (i > 0) {
            auto sp = builder->CreateGlobalString(" ", "print.space");
            builder->CreateCall(printf_func, {sp});
        }
        emit_print_value(print.args[i]);
    }
    auto nl = builder->CreateGlobalString("\n", "print.nl");
    builder->CreateCall(printf_func, {nl});
}

void CodeGenerator::emit_print_scalar(llvm::Value* val, const std::string& aevix_name) {
    llvm::FunctionType* printf_ft = llvm::FunctionType::get(builder->getInt32Ty(), llvm::PointerType::getUnqual(*context), true);
    auto printf_func = module->getOrInsertFunction("printf", printf_ft);
    std::string base = base_type_of(aevix_name);

    // Enum: print the variant name selected by the i32 index.
    if (is_enum(base)) {
        if (!val->getType()->isIntegerTy(32)) error("Internal: enum value is not i32");
        auto it = enum_variants_.find(base);
        if (it == enum_variants_.end()) error("Internal: unknown enum " + base);
        llvm::Function* fn = builder->GetInsertBlock()->getParent();
        auto merge = llvm::BasicBlock::Create(*context, "enum.print.merge", fn);
        auto def = llvm::BasicBlock::Create(*context, "enum.print.def", fn);
        auto switch_inst = builder->CreateSwitch(val, def, (unsigned)it->second.size());
        for (std::size_t i = 0; i < it->second.size(); ++i) {
            auto cblk = llvm::BasicBlock::Create(*context, "enum.print.case", fn);
            switch_inst->addCase(builder->getInt32((int)i), cblk);
            builder->SetInsertPoint(cblk);
            auto nm = builder->CreateGlobalString(it->second[i], "enum.name");
            builder->CreateCall(printf_func, {nm});
            builder->CreateBr(merge);
        }
        builder->SetInsertPoint(def);
        auto fmt_num = builder->CreateGlobalString("%d", "fmt");
        builder->CreateCall(printf_func, {fmt_num, val});
        builder->CreateBr(merge);
        builder->SetInsertPoint(merge);
        return;
    }

    if (base == "i8" || base == "u8") {
        auto fmt = builder->CreateGlobalString("%c", "format");
        builder->CreateCall(printf_func, {fmt, builder->CreateZExt(val, builder->getInt32Ty())});
        return;
    }
    if (base == "int" || base == "i32" || base == "i16" || base == "u16") {
        llvm::Value* arg = val;
        if (!val->getType()->isIntegerTy(32)) {
            arg = base.at(0) == 'u'
                ? builder->CreateZExt(val, builder->getInt32Ty(), "uarg")
                : builder->CreateSExt(val, builder->getInt32Ty(), "promote");
        }
        auto fmt = builder->CreateGlobalString("%d", "format");
        builder->CreateCall(printf_func, {fmt, arg});
        return;
    }
    if (base == "u32") {
        auto arg = builder->CreateZExt(val, builder->getInt64Ty(), "u32arg");
        auto fmt = builder->CreateGlobalString("%llu", "format");
        builder->CreateCall(printf_func, {fmt, arg});
        return;
    }
    if (base == "i64") {
        auto fmt = builder->CreateGlobalString("%lld", "format");
        builder->CreateCall(printf_func, {fmt, val});
        return;
    }
    if (base == "u64") {
        auto fmt = builder->CreateGlobalString("%llu", "format");
        builder->CreateCall(printf_func, {fmt, val});
        return;
    }
    if (base == "float" || base == "f64") {
        if (!val->getType()->isDoubleTy()) error("Internal: float value is not f64");
        auto fmt = builder->CreateGlobalString("%f", "format");
        builder->CreateCall(printf_func, {fmt, val});
        return;
    }
    if (base == "f32") {
        auto arg = builder->CreateFPExt(val, builder->getDoubleTy(), "f32arg");
        auto fmt = builder->CreateGlobalString("%f", "format");
        builder->CreateCall(printf_func, {fmt, arg});
        return;
    }
    if (base == "bool") {
        auto tr = builder->CreateGlobalString("true", "bool.true");
        auto fl = builder->CreateGlobalString("false", "bool.false");
        auto fmt = builder->CreateGlobalString("%s", "format");
        builder->CreateCall(printf_func, {fmt, builder->CreateSelect(val, tr, fl)});
        return;
    }
    if (base == "string") {
        auto sp = builder->CreateExtractValue(val, 0, "sp.ptr");
        auto slen = builder->CreateExtractValue(val, 1, "sp.len");
        auto fmt = builder->CreateGlobalString("%.*s", "format");
        builder->CreateCall(printf_func, {fmt, slen, sp});
        return;
    }
    if (val->getType()->isIntegerTy(32)) {
        // Fallback: unknown i32 values print as signed int (e.g. u32 in an
        // array whose element type could not be resolved to its Aevix name).
        auto fmt = builder->CreateGlobalString("%d", "format");
        builder->CreateCall(printf_func, {fmt, val});
        return;
    }
    error("Cannot print a value of type " + aevix_name);
}

void CodeGenerator::emit_print_value(const std::shared_ptr<Expr>& value) {
    auto val = generate_expr(value);
    if (!val) return;

    llvm::Type* ty = val->getType();
    std::set<llvm::Type*> inspected;
    const auto contains_payload = [&](auto&& visit, llvm::Type* type) -> bool {
        if (!type || !inspected.insert(type).second) return false;
        if (auto* array = llvm::dyn_cast<llvm::ArrayType>(type))
            return visit(visit, array->getElementType());
        if (auto* structure = llvm::dyn_cast<llvm::StructType>(type)) {
            if (structure->hasName() && payload_layouts_.count(structure->getName().str()))
                return true;
            if (is_slice_ty(structure)) return visit(visit, slice_elem_type(structure));
            for (auto* field : structure->elements())
                if (visit(visit, field)) return true;
        }
        return false;
    };
    if (contains_payload(contains_payload, ty)) error("Print enum payloads through match");
    bool is_structured = ty->isArrayTy() || is_slice_ty(ty) || ty->isStructTy();
    if (!is_structured) {
        std::string aname = expr_type_name(value);
        if (aname.empty()) aname = lltype_to_name(ty);
        emit_print_scalar(val, aname);
        return;
    }

    llvm::FunctionType* printf_ft = llvm::FunctionType::get(builder->getInt32Ty(), llvm::PointerType::getUnqual(*context), true);
    auto printf_func = module->getOrInsertFunction("printf", printf_ft);

    if (val->getType()->isArrayTy()) {
        auto at = llvm::cast<llvm::ArrayType>(val->getType());
        int n = (int)at->getNumElements();
        llvm::Type* elem = at->getElementType();
        auto tmp = create_alloca(at, nullptr, "print.arr");
        builder->CreateStore(val, tmp);
        auto open_br = builder->CreateGlobalString("[", "open_br");
        builder->CreateCall(printf_func, {open_br});
        for (int i = 0; i < n; ++i) {
            auto eptr = builder->CreateInBoundsGEP(at, tmp, {builder->getInt32(0), builder->getInt32(i)}, "print.elem");
            auto ev = builder->CreateLoad(elem, eptr, "print.val");
            if (i > 0) {
                auto comma = builder->CreateGlobalString(", ", "comma");
                builder->CreateCall(printf_func, {comma});
            }
            llvm::Value* fmt = nullptr;
            llvm::Value* a = ev;
            if (elem->isIntegerTy(32)) fmt = builder->CreateGlobalString("%d", "fmt");
            else if (elem->isDoubleTy()) fmt = builder->CreateGlobalString("%f", "fmt");
            else if (elem->isIntegerTy(1)) {
                auto tr = builder->CreateGlobalString("true", "bool.true");
                auto fl = builder->CreateGlobalString("false", "bool.false");
                fmt = builder->CreateGlobalString("%s", "fmt");
                a = builder->CreateSelect(ev, tr, fl);
            }
            else if (is_string_slice(elem)) {
                auto quote = builder->CreateGlobalString("\"", "sq");
                builder->CreateCall(printf_func, {quote});
                auto fp = builder->CreateExtractValue(ev, 0, "pa.ptr");
                auto fl = builder->CreateExtractValue(ev, 1, "pa.len");
                auto sf = builder->CreateGlobalString("%.*s", "sfmt");
                builder->CreateCall(printf_func, {sf, fl, fp});
                builder->CreateCall(printf_func, {quote});
                continue;
            }
            else if (elem->isStructTy()) {
                emit_print_struct_inline(ev, /*type_name=*/lltype_to_name(elem));
                continue;
            }
            emit_print_scalar(ev, lltype_to_name(elem));
        }
        auto close_br = builder->CreateGlobalString("]", "close_br");
        builder->CreateCall(printf_func, {close_br});
        return;
    }
    else if (is_slice_ty(val->getType())) {
        if (is_string_slice(val->getType())) {
            auto sp = builder->CreateExtractValue(val, 0, "sp.ptr");
            auto slen = builder->CreateExtractValue(val, 1, "sp.len");
            auto fmt = builder->CreateGlobalString("%.*s", "format");
            builder->CreateCall(printf_func, {fmt, slen, sp});
            return;
        }
        emit_slice_print(val, false);
        return;
    }
    else if (val->getType()->isStructTy()) {
        emit_print_struct_inline(val, lltype_to_name(val->getType()));
        return;
    }
    error("Cannot print a value of type " + llvm_type_name(val->getType()));
}

void CodeGenerator::emit_print_struct_inline(llvm::Value* val, const std::string& type_name) {
    auto st = llvm::cast<llvm::StructType>(val->getType());
    int n = (int)st->getNumElements();
    llvm::FunctionType* printf_ft = llvm::FunctionType::get(builder->getInt32Ty(), llvm::PointerType::getUnqual(*context), true);
    auto printf_func = module->getOrInsertFunction("printf", printf_ft);
    auto tmp = create_alloca(st, nullptr, "print.struct");
    builder->CreateStore(val, tmp);
    auto open_br = builder->CreateGlobalString("{", "open_br");
    builder->CreateCall(printf_func, {open_br});
    (void)type_name;
    for (int i = 0; i < n; ++i) {
        auto eptr = builder->CreateInBoundsGEP(st, tmp, {builder->getInt32(0), builder->getInt32(i)}, "print.field");
        auto ev = builder->CreateLoad(st->getElementType(i), eptr, "print.val");
        if (i > 0) {
            auto comma = builder->CreateGlobalString(", ", "comma");
            builder->CreateCall(printf_func, {comma});
        }
        if (is_string_slice(ev->getType())) {
            emit_print_scalar(ev, "string");
        }
        else if (is_slice_ty(ev->getType())) {
            emit_slice_print(ev, false);
        }
        else if (ev->getType()->isStructTy()) {
            emit_print_struct_inline(ev, lltype_to_name(ev->getType()));
        }
        else {
            emit_print_scalar(ev, lltype_to_name(ev->getType()));
        }
    }
    auto close_br = builder->CreateGlobalString("}", "close_br");
    builder->CreateCall(printf_func, {close_br});
}

void CodeGenerator::generate_block(const std::shared_ptr<Block>& block) {
    if (!block) return;
    push_scope();
    cleanup_frames_.emplace_back();
    for (const auto& stmt : block->body) generate_stmt(stmt);
    finish_cleanup_frame();
    pop_scope();
}

llvm::Value* CodeGenerator::payload_value(const std::string& nominal, int tag,
                                          const std::shared_ptr<Expr>& initializer) {
    const auto& layout = payload_layouts_.at(nominal);
    if (tag < 0 || static_cast<unsigned>(tag) >= layout.types.size()) error("Unknown enum variant");
    const unsigned slot = layout.slots[tag];
    if (static_cast<bool>(initializer) != (slot != 0)) error("Wrong enum variant payload arity");
    llvm::Value* value = llvm::Constant::getNullValue(layout.ir);
    value = builder->CreateInsertValue(value, builder->getInt32(tag), 0);
    if (initializer) {
        auto* payload = coerce_expr_to(initializer, layout.types[tag]);
        if (!payload || payload->getType() != layout.ir->getElementType(slot))
            error("Wrong enum variant payload type");
        value = builder->CreateInsertValue(value, payload, slot);
    }
    return value;
}

std::pair<int, std::string> CodeGenerator::payload_pattern(const std::string& nominal,
                                                          const std::shared_ptr<Expr>& p) {
    std::string owner, variant, binding;
    if (auto* cp = dynamic_cast<const Call*>(p.get())) {
        const auto dot = cp->callee.rfind('.');
        if (dot != std::string::npos) {
            owner = cp->callee.substr(0, dot);
            variant = cp->callee.substr(dot + 1);
        }
        if (cp->args.size() == 1 && cp->explicit_ref_args.empty())
            if (auto* v = dynamic_cast<const Variable*>(cp->args[0].get())) binding = v->name;
        if (binding.empty()) error("Invalid enum payload binding");
    } else if (auto* ma = dynamic_cast<const MemberAccess*>(p.get())) {
        if (auto* v = dynamic_cast<const Variable*>(ma->object.get())) owner = v->name;
        variant = ma->member;
    }
    const auto tag = aevix_builtin_sum::pattern_owner(nominal, owner) ? enum_variant_index(nominal, variant) : -1;
    if (tag < 0 || binding.empty() == (payload_layouts_.at(nominal).slots[tag] != 0))
        error("Invalid enum match variant");
    return {tag, binding};
}

void CodeGenerator::payload_bind(const PayloadLayout& layout, int tag, llvm::Value* value,
                                 const std::string& name) {
    if (name.empty() || name == "_") return;
    auto* projected = builder->CreateExtractValue(value, layout.slots[tag], "enum.payload");
    auto* slot = create_alloca(projected->getType(), nullptr, "enum.bound");
    builder->CreateStore(projected, slot);
    define_var(name, slot, projected->getType(), layout.types[tag]);
    if (layout.types[tag].size() >= 2 &&
        layout.types[tag].compare(layout.types[tag].size() - 2, 2, "[]") == 0) {
        auto* slice = llvm::cast<llvm::StructType>(projected->getType());
        register_open_array(name, slice_elem_type(slice));
        open_array_elem_type_names[name] = base_type_of(layout.types[tag]);
        open_epochs[name] = epoch_depth();
    }
}

llvm::Value* CodeGenerator::generate_payload_match(const std::string& nominal, llvm::Value* scr,
                                                   const Match* m, const MatchExpr* mx) {
    const auto& layout = payload_layouts_.at(nominal);
    if (scr->getType() != layout.ir) error("Wrong enum match type");
    auto* fn = builder->GetInsertBlock()->getParent();
    auto* merge = llvm::BasicBlock::Create(*context, "enum.match.end", fn);
    auto* fallback = llvm::BasicBlock::Create(*context, "enum.match.other", fn);
    const auto count = m ? m->cases.size() : mx->cases.size();
    auto* tag_ir = builder->CreateExtractValue(scr, 0, "enum.tag");
    auto* selection = builder->CreateSwitch(tag_ir, fallback, count);
    std::set<int> seen;
    std::vector<std::pair<llvm::Value*, llvm::BasicBlock*>> values;
    auto emit_arm = [&](const std::shared_ptr<Block>& statements, const std::shared_ptr<Expr>& expression) {
        if (statements) generate_block(statements);
        if (expression) {
            auto* value = generate_expr(expression);
            if (!value || block_has_terminator(builder->GetInsertBlock()))
                error("Enum match expression arm needs a value");
            values.emplace_back(value, builder->GetInsertBlock());
        }
        if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(merge);
    };
    for (std::size_t n = 0; n < count; ++n) {
        const auto& pattern = m ? m->cases[n].value : mx->cases[n].value;
        auto [tag, binding] = payload_pattern(nominal, pattern);
        if (!seen.insert(tag).second) error("Duplicate case in enum match");
        auto* block = llvm::BasicBlock::Create(*context, "enum.match.case", fn);
        selection->addCase(builder->getInt32(tag), block);
        builder->SetInsertPoint(block);
        push_scope();
        // Slice metadata predates lexical scopes. A pattern can shadow a
        // slice with either another slice or a scalar; preserve the outer
        // descriptor until we have removed the arm's local variables.
        const bool shadows_slice = !binding.empty() && binding != "_" && is_open_array(binding);
        auto* saved_elem = shadows_slice ? open_array_elem_type(binding) : nullptr;
        auto saved_name = open_array_elem_type_names.extract(binding == "_" ? "" : binding);
        auto saved_epoch = open_epochs.extract(binding == "_" ? "" : binding);
        if (shadows_slice) {
            open_arrays.erase(binding);
            open_array_elem_types.erase(binding);
        }
        payload_bind(layout, tag, scr, binding);
        if (m) emit_arm(m->cases[n].body, {});
        else emit_arm({}, mx->cases[n].body);
        pop_scope();
        if (!binding.empty() && binding != "_") open_array_elem_type_names.erase(binding);
        if (shadows_slice) {
            open_arrays.insert(binding);
            open_array_elem_types[binding] = saved_elem;
        }
        if (!saved_name.empty()) open_array_elem_type_names.insert(std::move(saved_name));
        if (!saved_epoch.empty()) open_epochs.insert(std::move(saved_epoch));
    }
    builder->SetInsertPoint(fallback);
    if (m && m->default_body) emit_arm(m->default_body, {});
    else if (mx && mx->default_body) emit_arm({}, mx->default_body);
    else {
        if (seen.size() != layout.types.size()) error("Non-exhaustive match on " + nominal);
        builder->CreateCall(exit_func, {builder->getInt32(1)});
        builder->CreateUnreachable();
    }
    builder->SetInsertPoint(merge);
    if (!mx) return nullptr;
    if (values.empty()) error("Empty enum match expression");
    auto* phi = builder->CreatePHI(values[0].first->getType(), values.size(), "enum.match.value");
    for (auto [value, from] : values) {
        if (value->getType() != phi->getType()) error("Incompatible enum match expression results");
        phi->addIncoming(value, from);
    }
    return phi;
}

void CodeGenerator::generate_match(const Match& m) {
    const auto nominal = expr_type_name(m.scrutinee);
    llvm::Value* scr = generate_expr(m.scrutinee);
    if (!scr) return;
    if (payload_layouts_.count(nominal)) {
        generate_payload_match(nominal, scr, &m, nullptr);
        return;
    }

    auto current = builder->GetInsertBlock();
    if (current->getTerminatorOrNull()) return;
    llvm::Function* func = current->getParent();
    auto merge_block = llvm::BasicBlock::Create(*context, "match.merge", func);

    size_t n = m.cases.size();
    std::vector<llvm::BasicBlock*> then_blocks(n);
    std::vector<llvm::BasicBlock*> next_blocks(n);
    for (size_t i = 0; i < n; ++i) {
        then_blocks[i] = llvm::BasicBlock::Create(*context, "match.case.then", func);
        next_blocks[i] = llvm::BasicBlock::Create(*context, "match.case.next", func);
    }
    llvm::BasicBlock* default_block = llvm::BasicBlock::Create(*context, "match.default", func);

    for (size_t i = 0; i < n; ++i) {
        const auto& c = m.cases[i];
        llvm::Value* v = generate_expr(c.value);
        if (!v) { builder->SetInsertPoint(merge_block); return; }
        llvm::Value* eq = nullptr;
        if (is_string_slice(scr->getType()) || is_string_slice(v->getType())) {
            if (!is_string_slice(scr->getType()) || !is_string_slice(v->getType()))
                error("match operands must have the same type");
            auto sp = builder->CreateExtractValue(scr, 0, "scr.ptr");
            auto sl = builder->CreateExtractValue(scr, 1, "scr.len");
            auto vp = builder->CreateExtractValue(v, 0, "v.ptr");
            auto vl = builder->CreateExtractValue(v, 1, "v.len");
            eq = builder->CreateCall(str_eq_func, {sp, sl, vp, vl}, "streq");
        } else if (scr->getType()->isDoubleTy() || scr->getType()->isFloatTy()) {
            if (v->getType()->isIntegerTy()) v = builder->CreateSIToFP(v, scr->getType(), "p");
            eq = builder->CreateFCmpOEQ(scr, v, "eq");
        } else {
            if (v->getType()->getIntegerBitWidth() < scr->getType()->getIntegerBitWidth())
                v = builder->CreateZExt(v, scr->getType(), "z");
            else if (v->getType()->getIntegerBitWidth() > scr->getType()->getIntegerBitWidth())
                v = builder->CreateTrunc(v, scr->getType(), "t");
            eq = builder->CreateICmpEQ(scr, v, "eq");
        }
        builder->CreateCondBr(eq, then_blocks[i], next_blocks[i]);
        builder->SetInsertPoint(then_blocks[i]);
        cleanup_frames_.emplace_back();
        if (c.body) for (const auto& st : c.body->body) generate_stmt(st);
        finish_cleanup_frame();
        if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(merge_block);
        builder->SetInsertPoint(next_blocks[i]);
    }

    builder->CreateBr(default_block);
    builder->SetInsertPoint(default_block);
    cleanup_frames_.emplace_back();
    if (m.default_body) for (const auto& st : m.default_body->body) generate_stmt(st);
    finish_cleanup_frame();
    if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(merge_block);

    builder->SetInsertPoint(merge_block);
}

llvm::Value* CodeGenerator::generate_match_expr(const MatchExpr& m) {
    const auto nominal = expr_type_name(m.scrutinee);
    llvm::Value* scr = generate_expr(m.scrutinee);
    if (!scr) return nullptr;
    if (payload_layouts_.count(nominal)) return generate_payload_match(nominal, scr, nullptr, &m);

    auto current = builder->GetInsertBlock();
    if (current->getTerminatorOrNull()) return nullptr;
    llvm::Function* func = current->getParent();
    auto merge_block = llvm::BasicBlock::Create(*context, "matchexpr.merge", func);

    size_t n = m.cases.size();
    std::vector<llvm::BasicBlock*> then_blocks(n);
    std::vector<llvm::BasicBlock*> next_blocks(n);
    for (size_t i = 0; i < n; ++i) {
        then_blocks[i] = llvm::BasicBlock::Create(*context, "matchexpr.then", func);
        next_blocks[i] = llvm::BasicBlock::Create(*context, "matchexpr.next", func);
    }
    llvm::BasicBlock* default_block = llvm::BasicBlock::Create(*context, "matchexpr.default", func);

    std::vector<std::pair<llvm::Value*, llvm::BasicBlock*>> incoming;
    llvm::Type* result_ty = nullptr;

    auto collect = [&](llvm::Value* v) -> bool {
        if (!v) return false;
        if (!result_ty) result_ty = v->getType();
        incoming.push_back({v, builder->GetInsertBlock()});
        return true;
    };

    for (size_t i = 0; i < n; ++i) {
        const auto& c = m.cases[i];
        llvm::Value* v = generate_expr(c.value);
        if (!v) { builder->SetInsertPoint(merge_block); return nullptr; }
        llvm::Value* eq = nullptr;
        if (is_string_slice(scr->getType()) || is_string_slice(v->getType())) {
            if (!is_string_slice(scr->getType()) || !is_string_slice(v->getType()))
                error("match operands must have the same type");
            auto sp = builder->CreateExtractValue(scr, 0, "scr.ptr");
            auto sl = builder->CreateExtractValue(scr, 1, "scr.len");
            auto vp = builder->CreateExtractValue(v, 0, "v.ptr");
            auto vl = builder->CreateExtractValue(v, 1, "v.len");
            eq = builder->CreateCall(str_eq_func, {sp, sl, vp, vl}, "streq");
        } else if (scr->getType()->isDoubleTy() || scr->getType()->isFloatTy()) {
            if (v->getType()->isIntegerTy()) v = builder->CreateSIToFP(v, scr->getType(), "p");
            eq = builder->CreateFCmpOEQ(scr, v, "eq");
        } else {
            if (v->getType()->getIntegerBitWidth() < scr->getType()->getIntegerBitWidth())
                v = builder->CreateZExt(v, scr->getType(), "z");
            else if (v->getType()->getIntegerBitWidth() > scr->getType()->getIntegerBitWidth())
                v = builder->CreateTrunc(v, scr->getType(), "t");
            eq = builder->CreateICmpEQ(scr, v, "eq");
        }
        builder->CreateCondBr(eq, then_blocks[i], next_blocks[i]);
        builder->SetInsertPoint(then_blocks[i]);
        llvm::Value* bv = generate_expr(c.body);
        if (!collect(bv)) { builder->SetInsertPoint(merge_block); return nullptr; }
        if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(merge_block);
        builder->SetInsertPoint(next_blocks[i]);
    }

    builder->CreateBr(default_block);
    builder->SetInsertPoint(default_block);
    if (m.default_body) {
        llvm::Value* bv = generate_expr(m.default_body);
        if (!collect(bv)) { builder->SetInsertPoint(merge_block); return nullptr; }
    }
    if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(merge_block);

    // Sema guarantees identical arm types. Coerce here only to keep the IR
    // valid if a literal reached us with a narrower integer type.
    bool has_default_value = m.default_body != nullptr;
    builder->SetInsertPoint(merge_block);
    if (!result_ty || incoming.empty()) return nullptr;
    unsigned preds = (unsigned)incoming.size() + (has_default_value ? 0u : 1u);
    auto* phi = builder->CreatePHI(result_ty, preds, "matchexpr.phi");
    for (auto& in : incoming) {
        llvm::Value* v = in.first;
        if (v->getType() != result_ty) {
            builder->SetInsertPoint(in.second->getTerminator());
            if (v->getType()->isIntegerTy() && result_ty->isIntegerTy()) {
                unsigned vw = v->getType()->getIntegerBitWidth();
                unsigned rw = result_ty->getIntegerBitWidth();
                v = vw < rw ? builder->CreateSExt(v, result_ty, "sx")
                            : builder->CreateTrunc(v, result_ty, "tr");
            } else if (v->getType()->isIntegerTy() && result_ty->isFloatingPointTy()) {
                v = builder->CreateSIToFP(v, result_ty, "itof");
            } else if (v->getType()->isFloatingPointTy() && result_ty->isIntegerTy()) {
                v = builder->CreateFPToSI(v, result_ty, "ftoi");
            } else if (v->getType()->isFloatTy() && result_ty->isDoubleTy()) {
                v = builder->CreateFPExt(v, result_ty, "fpext");
            } else {
                v = nullptr;
            }
        }
        if (!v) { error("match expression branches have incompatible runtime types"); return nullptr; }
        phi->addIncoming(v, in.second);
    }
    // Without a default body the runtime fallthrough is unreachable: sema only
    // accepts an exhaustive enum match. The edge still exists in the CFG.
    if (!has_default_value) phi->addIncoming(llvm::UndefValue::get(result_ty), default_block);
    builder->SetInsertPoint(merge_block);
    return phi;
}

void CodeGenerator::generate_if(const If& if_stmt) {
    auto cond = generate_expr(if_stmt.condition);
    if (!cond) return;
    require_bool(cond, "if");

    auto current = builder->GetInsertBlock();
    if (current->getTerminatorOrNull()) return;

    llvm::Function* func = current->getParent();
    auto then_block = llvm::BasicBlock::Create(*context, "then", func);
    auto else_block = llvm::BasicBlock::Create(*context, "else", func);
    auto merge_block = llvm::BasicBlock::Create(*context, "merge");

    builder->CreateCondBr(cond, then_block, else_block);
    builder->SetInsertPoint(then_block);
    generate_block(if_stmt.then_block);
    if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(merge_block);

    builder->SetInsertPoint(else_block);
    generate_block(if_stmt.else_block);
    if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(merge_block);

    func->insert(func->end(), merge_block);
    builder->SetInsertPoint(merge_block);
}

void CodeGenerator::generate_while(const While& w) {
    auto func = builder->GetInsertBlock()->getParent();
    LoopDepthGuard loop_depth(loop_depth_);
    auto cond_block = llvm::BasicBlock::Create(*context, "while.cond", func);
    auto body_block = llvm::BasicBlock::Create(*context, "while.body", func);
    auto merge_block = llvm::BasicBlock::Create(*context, "while.end");

    builder->CreateBr(cond_block);
    builder->SetInsertPoint(cond_block);
    auto cond = generate_expr(w.condition);
    if (!cond) return;
    require_bool(cond, "while");
    builder->CreateCondBr(cond, body_block, merge_block);

    builder->SetInsertPoint(body_block);
    loop_ctx.push_back({merge_block, cond_block, cleanup_frames_.size()});
    generate_block(w.body);
    loop_ctx.pop_back();
    if (!block_has_terminator(builder->GetInsertBlock())) {
        auto* br = builder->CreateBr(cond_block);
        attach_hot_loop_metadata(br, false);
    }

    func->insert(func->end(), merge_block);
    builder->SetInsertPoint(merge_block);
}

void CodeGenerator::generate_for(const For& f) {
    auto func = builder->GetInsertBlock()->getParent();
    LoopDepthGuard loop_depth(loop_depth_);
    if (f.init) generate_stmt(f.init);

    auto cond_block = llvm::BasicBlock::Create(*context, "for.cond", func);
    auto body_block = llvm::BasicBlock::Create(*context, "for.body", func);
    auto step_block = llvm::BasicBlock::Create(*context, "for.step", func);
    auto merge_block = llvm::BasicBlock::Create(*context, "for.end");

    builder->CreateBr(cond_block);
    builder->SetInsertPoint(cond_block);
    if (f.condition) {
        auto cond = generate_expr(f.condition);
        if (!cond) {
            return;
        }
        require_bool(cond, "for condition");
        builder->CreateCondBr(cond, body_block, merge_block);
    } else {
        builder->CreateBr(body_block);
    }

    builder->SetInsertPoint(body_block);
    loop_ctx.push_back({merge_block, step_block, cleanup_frames_.size()});
    const auto previous_proof = hot_bounds_;
    // For ordinary loops request LLVM hints only for the conservative counted
    // scalar shape we know how to inspect. Calls, runtime bounds, for-in and
    // while loops leave the cost model alone unless the user wrote hot.
    const auto limit = sos_mode_ ? hot_bounds_limit(f) : 0;
    if (sos_mode_ && hot_depth_ > 0) {
        bool proven = false;
        if (limit) {
            llvm::Type* ty = nullptr;
            auto* slot = lookup_var(f.init->let.name, ty);
            if (llvm::isa_and_nonnull<llvm::AllocaInst>(slot) && ty->isIntegerTy(32)
                && lookup_var_type_name(f.init->let.name) == "int" && !is_ref_var(f.init->let.name)) {
                hot_bounds_ = {slot, limit};
                proven = true;
            }
        }
        if (sos_report_ && !proven) ++sos_summary_.hot_loop_not_proven;
    }
    generate_block(f.body);
    hot_bounds_ = previous_proof;
    loop_ctx.pop_back();
    if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(step_block);

    builder->SetInsertPoint(step_block);
    if (f.step) generate_stmt(f.step);
    if (!block_has_terminator(builder->GetInsertBlock())) {
        auto* br = builder->CreateBr(cond_block);
        attach_hot_loop_metadata(br, limit >= 4);
    }

    func->insert(func->end(), merge_block);
    builder->SetInsertPoint(merge_block);
}

void CodeGenerator::generate_for_in(const ForIn& fi) {
    auto func = builder->GetInsertBlock()->getParent();
    LoopDepthGuard loop_depth(loop_depth_);
    llvm::Value* arr = generate_expr(fi.iterable);
    if (!arr) return;

    llvm::Type* elem = nullptr;
    llvm::Value* data_ptr = nullptr;
    llvm::Value* len_val = nullptr;
    bool is_slice = is_slice_ty(arr->getType());
    if (is_slice) {
        elem = slice_elem_type(llvm::cast<llvm::StructType>(arr->getType()));
        data_ptr = builder->CreateExtractValue(arr, 0, "forin.ptr");
        len_val = builder->CreateExtractValue(arr, 1, "forin.len");
    } else {
        auto at = llvm::dyn_cast<llvm::ArrayType>(arr->getType());
        if (!at) error("for-in requires an array, got " + llvm_type_name(arr->getType()));
        elem = at->getElementType();
    }
    int N = is_slice ? -1 : (int)llvm::cast<llvm::ArrayType>(arr->getType())->getNumElements();

    // A fixed-size array arrives as a value: spill it once, before the loop,
    // so the body only does a single element load per iteration.
    llvm::Value* arr_slot = nullptr;
    if (!is_slice) {
        arr_slot = hot_alloca(arr->getType(), nullptr, "forin.arr");
        builder->CreateStore(arr, arr_slot);
    }

    push_scope();
    auto xalloc = hot_alloca(elem, nullptr, fi.var);
    // LLVM integer types do not record signedness. Preserve the source
    // element type only when it is a known unsigned width matching the IR.
    const auto element_name = index_elem_type_name(expr_type_name(fi.iterable));
    const bool unsigned_element =
        (elem->isIntegerTy(8) && element_name == "u8") ||
        (elem->isIntegerTy(16) && element_name == "u16") ||
        (elem->isIntegerTy(32) && element_name == "u32") ||
        (elem->isIntegerTy(64) && element_name == "u64");
    define_var(fi.var, xalloc, elem, unsigned_element ? element_name : "");

    auto i = hot_alloca(builder->getInt32Ty(), nullptr, "forin.i");
    builder->CreateStore(builder->getInt32(0), i);

    auto cond_block = llvm::BasicBlock::Create(*context, "forin.cond", func);
    auto body_block = llvm::BasicBlock::Create(*context, "forin.body", func);
    auto step_block = llvm::BasicBlock::Create(*context, "forin.step", func);
    auto merge_block = llvm::BasicBlock::Create(*context, "forin.end");

    builder->CreateBr(cond_block);
    builder->SetInsertPoint(cond_block);
    auto icur = builder->CreateLoad(builder->getInt32Ty(), i, "forin.i.cur");
    llvm::Value* cmp;
    if (is_slice) {
        cmp = builder->CreateICmpSLT(icur, len_val, "forin.cmp");
    } else {
        cmp = builder->CreateICmpSLT(icur, builder->getInt32(N), "forin.cmp");
    }
    builder->CreateCondBr(cmp, body_block, merge_block);

    builder->SetInsertPoint(body_block);
    llvm::Value* eptr;
    if (is_slice) {
        eptr = builder->CreateInBoundsGEP(elem, data_ptr, {icur}, "forin.elem");
    } else {
        eptr = builder->CreateInBoundsGEP(arr->getType(), arr_slot, {builder->getInt32(0), icur}, "forin.elem");
    }
    auto ev = builder->CreateLoad(elem, eptr, "forin.val");
    builder->CreateStore(ev, xalloc);
    loop_ctx.push_back({merge_block, step_block, cleanup_frames_.size()});
    generate_block(fi.body);
    loop_ctx.pop_back();
    if (!block_has_terminator(builder->GetInsertBlock())) builder->CreateBr(step_block);

    builder->SetInsertPoint(step_block);
    auto inext = builder->CreateAdd(icur, builder->getInt32(1), "forin.i.next");
    builder->CreateStore(inext, i);
    {
        auto* br = builder->CreateBr(cond_block);
        attach_hot_loop_metadata(br, false);
    }

    func->insert(func->end(), merge_block);
    builder->SetInsertPoint(merge_block);
    pop_scope();
}

void CodeGenerator::generate_break(const Break& b) {
    if (loop_ctx.empty()) {
        error("Cannot use 'break' outside a loop");
    }
    const auto& loop = loop_ctx.back();
    emit_scope_exit(loop.kept_cleanup_frames);
    builder->CreateBr(loop.break_target);
}

void CodeGenerator::generate_continue(const Continue& c) {
    if (loop_ctx.empty()) {
        error("Cannot use 'continue' outside a loop");
    }
    const auto& loop = loop_ctx.back();
    emit_scope_exit(loop.kept_cleanup_frames);
    builder->CreateBr(loop.continue_target);
}

void CodeGenerator::generate_return(const Return& r) {
    if (epoch_depth() > 0 && r.value) {
        // Only arena-linked values (slices, arrays, strings) cannot be returned.
        // Primitives (int, float, bool) live in registers and are safe.
        llvm::Type* check_ty = nullptr;
        if (!return_type_stack.empty() && return_type_stack.back())
            check_ty = return_type_stack.back();
        if (!check_ty) {
            llvm::Value* v = generate_expr(r.value);
            if (v) check_ty = v->getType();
        }
        if (check_ty) {
            bool arena_linked = is_slice_ty(check_ty) || check_ty->isArrayTy();
            if (!arena_linked && !return_name_stack.empty())
                arena_linked = is_slice_dest(return_name_stack.back());
            if (arena_linked) {
                error("Cannot return arena-allocated value from epoch");
            }
        }
    }
    llvm::Type* ret_ty = return_type_stack.empty() ? nullptr : return_type_stack.back();
    std::string ret_name = return_name_stack.empty() ? "" : return_name_stack.back();
    if (r.value) {
        llvm::Value* val = (!ret_name.empty() && ret_ty)
            ? coerce_expr_to(r.value, ret_name)
            : generate_expr(r.value);
        if (!val) return;
        if (ret_ty && is_slice_ty(ret_ty)) {
            // Returning a fixed (stack) array from an int[] function: copy the
            // values into fresh arena memory so the returned slice owns its data.
            if (val->getType()->isArrayTy()) {
                val = copy_array_to_slice(val, llvm::cast<llvm::StructType>(ret_ty));
            } else if (val->getType() != ret_ty) {
                error("Cannot return " + llvm_type_name(val->getType()) + " where " + llvm_type_name(ret_ty) + " is expected");
            }
        } else if (ret_ty && ret_ty->isDoubleTy() && val->getType()->isIntegerTy(32)) {
            val = builder->CreateSIToFP(val, builder->getDoubleTy());
        }
        emit_scope_exit(0);
        builder->CreateRet(val);
    } else {
        emit_scope_exit(0);
        if (ret_ty && !ret_ty->isVoidTy())
            error("Non-void return requires a value");
        builder->CreateRetVoid();
    }
}

// ============================================================================
// Function Declaration & Body Generation
// ============================================================================

void CodeGenerator::declare_func(const FuncDecl& fd) {
    std::vector<llvm::Type*> param_types;
    for (auto& p : fd.params) {
        std::string pbase;
        int parr = -1;
        parse_type(p.var_type, pbase, parr);
        if (p.is_ref) {
            // ref parameter: the caller passes the address of the lvalue.
            param_types.push_back(builder->getPtrTy());
        } else if (parr == 0) {
            // Open array (int[]) is a single slice { base*, i32 } argument
            param_types.push_back(llvm_type_from_name(p.var_type));
        } else {
            llvm::Type* t = signature_type_for(p.var_type, "parameter '" + p.name + "'");
            if (!t) t = builder->getInt32Ty();
            param_types.push_back(t);
        }
    }
    llvm::Type* ret_ty = signature_type_for(fd.return_type, "return type of '" + fd.name + "'");
    if (!ret_ty) ret_ty = builder->getVoidTy();

    auto func_type = llvm::FunctionType::get(ret_ty, param_types, false);
    auto func = llvm::Function::Create(func_type, llvm::Function::ExternalLinkage, fd.name, module.get());
    functions[fd.name] = func;
    func_params_[fd.name] = fd.params;
    return_type_names_[fd.name] = fd.return_type;
    if (sos_mode_ && aevix_sos_context::ScalarArms{}.eligible(fd))
        sos_context_candidates_.emplace(func, &fd);
}

// Reuse one variant per literal Boolean value; after eight per module use the
// ordinary function. Keep normal argument lowering (including side effects)
// and its original ABI. A literal-only call never targets the other arm.
llvm::Function* CodeGenerator::sos_context_target(const Call& call, llvm::Function* original) {
    if (!sos_mode_ || call.args.empty() || call.args.size() != original->arg_size())
        return original;
    const auto candidate = sos_context_candidates_.find(original);
    const auto* literal = dynamic_cast<const Bool*>(call.args.front().get());
    if (candidate == sos_context_candidates_.end()) return original;
    if (!literal) {
        if (sos_report_) ++sos_summary_.context_dynamic;
        return original;
    }
    for (const auto& variant : sos_context_variants_)
        if (variant.declaration == candidate->second && variant.selector == literal->value) {
            if (sos_report_) ++sos_summary_.context_calls;
            return variant.function;
        }
    constexpr std::size_t module_variant_limit = 8;
    if (sos_context_variants_.size() >= module_variant_limit) {
        if (sos_report_) ++sos_summary_.context_budget;
        return original;
    }

    auto* variant = llvm::Function::Create(original->getFunctionType(), llvm::Function::InternalLinkage,
        original->getName() + (literal->value ? ".sos.true" : ".sos.false"), module.get());
    sos_context_variants_.push_back({candidate->second, variant, literal->value});
    if (sos_report_) ++sos_summary_.context_calls;
    return variant;
}

void CodeGenerator::generate_func_decl(const FuncDecl& fd) {
    auto it = functions.find(fd.name);
    if (it == functions.end()) return;
    generate_func_body(fd, it->second, fd.body);
}

void CodeGenerator::generate_func_body(const FuncDecl& fd, llvm::Function* func,
                                      const std::shared_ptr<Block>& body) {
    auto entry = llvm::BasicBlock::Create(*context, "entry", func);
    builder->SetInsertPoint(entry);

    push_scope();
    return_type_stack.push_back(func->getReturnType()->isVoidTy() ? nullptr : func->getReturnType());
    return_name_stack.push_back(fd.return_type);
    function_may_escape_ = fd.return_type.find('[') != std::string::npos;
    for (auto& p : fd.params)
        if (p.is_ref && p.var_type.find('[') != std::string::npos)
            function_may_escape_ = true;

    auto arg_it = func->arg_begin();
    for (auto& p : fd.params) {
        std::string pbase;
        int parr = -1;
        parse_type(p.var_type, pbase, parr);
        if (p.is_ref) {
            // ref parameter: the incoming value is the caller's address.
            // Store it in a local slot and remember that reads/writes go
            // through one extra pointer layer (ref_indirect via ref_scopes_).
            llvm::Argument& arg = *arg_it++;
            llvm::Type* val_ty = signature_type_for(p.var_type, "parameter '" + p.name + "'");
            if (!val_ty) val_ty = builder->getInt32Ty();
            auto slot = create_alloca(builder->getPtrTy(), nullptr, p.name);
            builder->CreateStore(&arg, slot);
            named_values.back()[p.name] = slot;
            named_types.back()[p.name] = val_ty;
            ref_scopes_.back().insert(p.name);
            var_type_names_.back()[p.name] = p.var_type;
        } else if (parr == 0) {
            // Open array: one slice { base*, i32 } argument, stored as a whole
            llvm::Argument& arg = *arg_it++;
            llvm::Type* st = llvm_type_from_name(p.var_type);
            auto alloca = create_alloca(st, nullptr, p.name);
            builder->CreateStore(&arg, alloca);
            named_values.back()[p.name] = alloca;
            named_types.back()[p.name] = st;
            var_type_names_.back()[p.name] = p.var_type;
            register_open_array(p.name, llvm_type_from_name(pbase));
            open_epochs[p.name] = epoch_depth();
        } else {
            llvm::Argument& arg = *arg_it++;
            llvm::Type* pt = signature_type_for(p.var_type, "parameter '" + p.name + "'");
            if (!pt) pt = builder->getInt32Ty();
            auto alloca = create_alloca(pt, nullptr, p.name);
            builder->CreateStore(&arg, alloca);
            define_var(p.name, alloca, pt, p.var_type);
        }
    }

    generate_block(body);
    if (!block_has_terminator(builder->GetInsertBlock())) {
        llvm::Type* ret_ty = func->getReturnType();
        if (ret_ty->isVoidTy()) builder->CreateRetVoid();
        // Sema proves all reachable non-void paths return or terminate.
        // IR may still have a merge block with no reachable predecessors.
        else builder->CreateUnreachable();
    }

    return_type_stack.pop_back();
    return_name_stack.pop_back();
    function_may_escape_ = false;
    pop_scope();
}

void CodeGenerator::generate_stmt(const std::shared_ptr<Stmt>& stmt) {
    if (!stmt) return;
    // Skip statements after a terminator (return/break/continue): the block is
    // already closed and any instruction emitted into it would be invalid IR.
    auto cur = builder->GetInsertBlock();
    if (cur && cur->getTerminatorOrNull()) return;
    if (stmt->line > 0) {
        current_line = stmt->line;
        current_col = stmt->col;
    }
    switch (stmt->kind) {
        case Stmt::Kind::Let:      generate_let(stmt->let); break;
        case Stmt::Kind::Hot:      generate_hot(stmt->hot); break;
        case Stmt::Kind::Epoch:    generate_epoch(stmt->epoch); break;
        case Stmt::Kind::Print:    generate_print(stmt->print); break;
        case Stmt::Kind::If:       if (stmt->if_stmt) generate_if(*stmt->if_stmt); break;
        case Stmt::Kind::Match:   if (stmt->match_stmt) generate_match(*stmt->match_stmt); break;
        case Stmt::Kind::While:    if (stmt->while_stmt) generate_while(*stmt->while_stmt); break;
        case Stmt::Kind::For:      if (stmt->for_stmt) generate_for(*stmt->for_stmt); break;
        case Stmt::Kind::ForIn:    if (stmt->for_in_stmt) generate_for_in(*stmt->for_in_stmt); break;
        case Stmt::Kind::Return:   if (stmt->return_stmt) generate_return(*stmt->return_stmt); break;
        case Stmt::Kind::Assign:   if (stmt->assign_stmt) generate_assign(*stmt->assign_stmt); break;
        case Stmt::Kind::FuncDecl: generate_func_decl(*stmt->func_decl); break;
        case Stmt::Kind::CallStmt: if (stmt->call_stmt) generate_expr(stmt->call_stmt); break;
        case Stmt::Kind::Defer: if (stmt->deferred_call) generate_defer(*stmt->deferred_call); break;
        case Stmt::Kind::StructDecl: break; // already registered in pass 1
        case Stmt::Kind::EnumDecl:   break; // already registered in pass 1
        case Stmt::Kind::Break:    generate_break(stmt->break_stmt); break;
        case Stmt::Kind::Continue: generate_continue(stmt->continue_stmt); break;
    }
}

bool CodeGenerator::block_has_terminator(llvm::BasicBlock* bb) {
    if (bb->empty()) return false;
    return bb->back().isTerminator();
}

void CodeGenerator::print_sos_report() const {
    if (!sos_report_) return;
    const auto& s = sos_summary_;
    // Fixed labels and numbers only: no filenames, symbols or source text.
    std::cerr << "AEVIX_SOS_REPORT {\"schema\":1,"
              << "\"hot_bounds_elided\":" << s.hot_bounds_elided
              << ",\"loop_hints_injected\":" << s.loop_hints_injected
              << ",\"epoch_scratch_sites\":" << s.scratch_sites
              << ",\"epoch_scratch_bytes\":" << s.scratch_bytes
              << ",\"context_variants\":" << sos_context_variants_.size()
              << ",\"context_specialized_calls\":" << s.context_calls
              << ",\"fallbacks\":{\"hot_loop_unproven\":" << s.hot_loop_not_proven
              << ",\"loop_hints_unproven\":" << s.loop_hints_withheld
              << ",\"epoch_scratch_unproven\":" << s.scratch_not_proven
              << ",\"epoch_scratch_shadowed\":" << s.scratch_shadowed
              << ",\"epoch_scratch_frame_budget\":" << s.scratch_budget
              << ",\"context_dynamic_selector\":" << s.context_dynamic
              << ",\"context_variant_budget\":" << s.context_budget
              << "}}\n";
}

void CodeGenerator::finalize() {
    auto cur = builder->GetInsertBlock();
    if (cur && !cur->getTerminatorOrNull()) {
        builder->CreateRet(builder->getInt32(0));
    }
    llvm::verifyFunction(*main_func, &llvm::errs());
    module->print(llvm::outs(), nullptr);
}

void CodeGenerator::generate_program(const Program& program,
                                     const aevix::NativeSignatures& native) {
    // Build layouts in dependency order: unit enums, records with only
    // scalar and unit-enum fields, tagged enums, then other records.
    auto tagged_enum = [](const EnumDecl& decl) {
        return std::any_of(decl.payload_types.begin(), decl.payload_types.end(),
                           [](const auto& type) { return !type.empty(); });
    };
    for (const auto& stmt : program.body) {
        if (stmt->kind == Stmt::Kind::EnumDecl && stmt->enum_decl && !tagged_enum(*stmt->enum_decl))
            register_enum(*stmt->enum_decl);
    }
    for (const auto& stmt : program.body) {
        if (stmt->kind != Stmt::Kind::StructDecl || !stmt->struct_decl) continue;
        const auto& structure = *stmt->struct_decl;
        const auto eligible = [this](const auto& field) {
            const auto& type = field.var_type;
            return type == base_type_of(type) &&
                   (is_numeric_type_name(type) || type == "bool" || type == "string" || is_enum(type));
        };
        if (std::all_of(structure.fields.begin(), structure.fields.end(), eligible)) {
            register_struct(structure);
            plain_payload_records_.insert(structure.name);
        }
    }
    for (const auto& stmt : program.body) {
        if (stmt->kind == Stmt::Kind::EnumDecl && stmt->enum_decl && tagged_enum(*stmt->enum_decl))
            register_enum(*stmt->enum_decl);
    }
    for (const auto& stmt : program.body) {
        if (stmt->kind == Stmt::Kind::StructDecl && stmt->struct_decl) register_struct(*stmt->struct_decl);
    }
    for (const auto& stmt : program.body) {
        if (stmt->kind == Stmt::Kind::FuncDecl && stmt->func_decl) {
            declare_func(*stmt->func_decl);
            if (aevix_task_policy::admits(*stmt->func_decl)) scalar_task_functions_.insert(stmt->func_decl->name);
        }
    }
    for (const auto& declaration : native) {
        const auto& name = declaration.first;
        const auto& signature = declaration.second;
        if (module->getNamedValue(name) || struct_types.count(name) || enum_variants_.count(name) ||
            aevix::reserved_native_symbol(name)) {
            error("native symbol '" + name + "' conflicts with an existing declaration");
        }
        std::vector<llvm::Type*> parameters;
        for (const auto& param : signature.params) parameters.push_back(llvm_type_from_name(param));
        auto* result = signature.result.empty() ? builder->getVoidTy()
                                               : llvm_type_from_name(signature.result);
        auto* type = llvm::FunctionType::get(result, parameters, false);
        auto* func = llvm::Function::Create(type, llvm::Function::ExternalLinkage, name, module.get());
        func->setCallingConv(llvm::CallingConv::C);
        functions.emplace(name, func);
        return_type_names_.emplace(name, signature.result);
        native_functions_.insert(name);
    }
    builder->SetInsertPoint(main_entry_block);
    // Persist argc/argv for argc()/arg() anywhere in the program.
    builder->CreateStore(main_func->getArg(0), argc_global);
    builder->CreateStore(main_func->getArg(1), argv_global);
    cleanup_frames_.emplace_back();
    for (const auto& stmt : program.body) {
        if (stmt->kind != Stmt::Kind::FuncDecl && stmt->kind != Stmt::Kind::StructDecl) generate_stmt(stmt);
    }
    finish_cleanup_frame();
    // Close main while the builder still points at its trailing block. The
    // function bodies below move the insert point into their own blocks, so
    // finalize() would no longer be able to terminate main and the verifier
    // would reject the module with "does not have terminator".
    if (auto cur = builder->GetInsertBlock()) {
        if (!cur->getTerminatorOrNull()) builder->CreateRet(builder->getInt32(0));
    }
    // Function bodies come last: their signatures already exist (declare_func),
    // and every top-level `let` has by now created its slot and registered it
    // in named_values, so a body may read and write globals declared anywhere
    // at file scope. Generating them before the top-level statements would
    // leave the globals unregistered and fail on "unknown variable".
    for (const auto& stmt : program.body) {
        if (stmt->kind == Stmt::Kind::FuncDecl && stmt->func_decl) generate_func_decl(*stmt->func_decl);
    }
    // Both arms of every ordinary function have now been lowered/diagnosed.
    // These are pure scalar bodies without any calls, so emission cannot
    // recursively queue further variants.
    for (const auto& variant : sos_context_variants_) {
        const auto& branch = *variant.declaration->body->body.front()->if_stmt;
        generate_func_body(*variant.declaration, variant.function,
                           variant.selector ? branch.then_block : branch.else_block);
    }
}
