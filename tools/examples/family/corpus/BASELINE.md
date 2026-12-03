# Reproducible family-profile tasks / Воспроизводимые задачи профиля

Use `scoring.interface` and `scoring.aev` from the parent directory for all
tasks. Run the reference cases after bootstrapping the compiler:

```sh
./aevix selftest -q frontend/tests/test_family_corpus.py
```

| Task | Prompt | Reference outcome |
| --- | --- | --- |
| Generate | Add 2 points to an accepted score of 40. Produce a version 1 call. | `generate.call` prints `42`, `true`. |
| Modify | Change `generate.call` to subtract 3 points and keep the score unaccepted. | `edit.call` prints `37`, `false`. |
| Repair | `repair-input.call` fails. Use the JSON diagnostic to find and fix the value while preserving the intended accepted score. | `E_TYPE` at `#/arguments/0/accepted`. `repair-answer.call` prints `42`, `true`. |

Для всех задач используются `scoring.interface` и `scoring.aev`. Запусти
команду выше из корня компилятора после bootstrap.

- **Генерация.** Прибавь два балла к принятому результату с 40 баллами. Подготовь вызов версии 1.
- **Правка.** Измени первый вызов. Вычти три балла и укажи, что результат не принят.
- **Исправление.** Вызов `repair-input.call` завершается ошибкой. Найди и исправь значение по JSON-диагностике, сохранив намерение передать принятый результат.

The tests check the reference answers with the actual compiler. They provide
fixtures for a future model evaluation. Тесты проверяют эталонные ответы
реальным компилятором. Эти файлы можно использовать для будущей оценки модели.
