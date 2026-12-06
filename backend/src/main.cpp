// ============================================================================
// Aevix Backend: Compiler Entry Point
//
// This module is the main driver for the backend. It parses the AST from JSON,
// invokes the CodeGenerator to emit LLVM IR, and handles top-level errors.
// ============================================================================
#include "json_reader.hpp"
#include "codegen.hpp"
#include "native_signatures.hpp"
#include <iostream>
#include <stdexcept>

int main(int argc, char** argv) {
    if (argc < 2) {
        std::cerr << "Usage: aevix-backend <ast.json> [source.aev] [--native-signatures <path>]" << std::endl;
        return 1;
    }

    try {
        const auto args = aevix::parse_native_driver_args(argc, argv);
        const auto signatures = aevix::read_native_signatures(args.signatures);
        Program program = parse_json(argv[1]);
        CodeGenerator generator;
        if (!args.source.empty()) generator.set_file(args.source);
        generator.generate_program(program, signatures);
        generator.finalize();
        generator.print_sos_report();
    } catch (const std::runtime_error& e) {
        std::cerr << "❌ Codegen error: " << e.what() << std::endl;
        return 1;
    }

    return 0;
}
