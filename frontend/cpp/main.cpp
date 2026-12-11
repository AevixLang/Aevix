#include "ast.hpp"
#include "lexer.hpp"
#include "parser.hpp"
#include "importer.hpp"
#include "json_out.hpp"
#include <filesystem>
#include <iostream>
#include <fstream>
#include <string>

// find_stdlib walks up from the compiler's own location looking for a stdlib/
// directory. `std:` must resolve relative to the toolchain, not to the
// importing file — sources can live anywhere, the compiler cannot.
static std::string find_stdlib(const std::string& argv0) {
    std::error_code ec;
    std::filesystem::path exe = std::filesystem::absolute(argv0, ec);
    if (ec) return "";
    std::string d = exe.parent_path().string();
    while (!d.empty()) {
        if (std::filesystem::is_directory(d + "/stdlib")) return d + "/stdlib";
        std::string parent = std::filesystem::path(d).parent_path().string();
        if (parent == d) break;
        d = parent;
    }
    return "";
}

int main(int argc, char** argv) {
    std::string out_path = "ast.json";
    std::string src_path;

    bool parse_only = false;

    // Parse args
    for (int i = 1; i < argc; i++) {
        std::string arg = argv[i];
        if (arg == "-o" && i + 1 < argc) {
            out_path = argv[++i];
        } else if (arg == "--parse-only") {
            parse_only = true;
        } else if (arg.starts_with("-")) {
            std::cerr << "Unknown flag: " << arg << "\n";
            return 1;
        } else {
            src_path = arg;
        }
    }

    if (src_path.empty()) {
        std::cerr << "Usage: aevix-frontend <file.aev> [-o <output.json>] [--parse-only]\n";
        return 1;
    }

    try {
        aevix::Program prog;
        if (parse_only) {
            prog = aevix::ImportResolver::parse_file(src_path);
            prog.sources.assign(prog.body.size(), std::filesystem::canonical(src_path).string());
        } else {
            aevix::ImportResolver resolver;
            resolver.stdlib_dir_ = find_stdlib(argv[0]);
            prog = resolver.load(src_path);
        }
        if (!parse_only) aevix::materialize_generic_records(prog);
        aevix::materialize_builtin_sums(prog);
        std::string json = aevix::JsonWriter::to_json(prog);

        std::ofstream out(out_path);
        out << json;
        out.close();
        if (!out) throw std::runtime_error("Cannot write AST: " + out_path);

        {
            std::string provenance_path = out_path + ".sources.json";
            std::ofstream provenance(provenance_path);
            provenance << aevix::JsonWriter::sources_json(prog);
            provenance.close();
            if (!provenance) throw std::runtime_error("Cannot write AST source map: " + provenance_path);
        }

        std::cout << "AST saved to " << out_path << "\n";
    } catch (const aevix::ImportError& e) {
        std::cerr << "Import error: " << e.what() << "\n";
        if (!e.source.empty() && e.line > 0 && e.column > 0) {
            std::cerr << "  --> " << e.source << ":" << e.line << ":" << e.column << "\n";
        }
        return 1;
    } catch (const std::exception& e) {
        std::cerr << "Parse error: " << e.what() << "\n";
        return 1;
    }

    return 0;
}
