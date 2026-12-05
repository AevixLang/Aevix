"""Verify lexical path joining through the native CLI."""

from test_file_streams import run_stream

def test_join_paths_lexically(tmp_path):
    result = run_stream(tmp_path, '''
import "std:path" as p;
print p.path_join("root", "file");
print p.path_join("root/", "файл");
print p.path_join("root", "/absolute");
print p.path_join("", "relative");
print p.path_join("root", "");
print p.path_join("root", "../other");
''')
    assert result.returncode == 0, result.stderr + result.stdout
    assert result.stdout.splitlines()[-6:] == [
        "root/file", "root/файл", "/absolute", "relative", "root", "root/../other",
    ]
