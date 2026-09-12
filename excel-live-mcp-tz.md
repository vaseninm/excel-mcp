# ТЗ: Excel Live MCP Bridge для macOS

## 1. Цель

Создать локальный MCP-сервер для macOS, который позволяет внешнему агенту (Codex / ChatGPT Desktop / Claude Code / любой MCP-клиент) управлять **открытой книгой Microsoft Excel в реальном времени** через Office.js Add-in.

Основной сценарий:

- пользователь работает в Excel как в основном визуальном интерфейсе;
- агент работает в полноценной project folder;
- агент читает и изменяет текущую workbook через MCP;
- изменения сразу видны в Excel;
- Excel сам пересчитывает формулы;
- пользователь после каждой итерации визуально проверяет результат;
- агент может выполнять сотни последовательных итераций без необходимости каждый раз заново загружать `.xlsx`.

---

## 2. Архитектура

```text
Codex / MCP Client
│
│ stdio MCP
▼
Local MCP Server
│
│ localhost WebSocket / SSE
▼
Excel Office.js Add-in
│
│ Office.js
▼
Microsoft Excel for Mac
│
▼
Open Workbook
```

Codex при этом работает с project folder:

```text
/project
├── model.xlsx
├── MODEL.md
├── requirements.md
├── assumptions.md
├── data/
├── scripts/
└── iterations/
```

Принцип:

- **Excel** — текущее исполняемое состояние модели;
- **project folder** — долговременный контекст, документация, исходные данные и история решений;
- **Codex** — основной agent runtime;
- **MCP bridge** — интерфейс между агентом и живым Excel.

---

## 3. Проекты-доноры

### 3.1 `open-excel`

Использовать как основной источник Excel execution layer:

- Office.js integration;
- чтение и запись values;
- чтение и запись formulas;
- formatting;
- sheet structure;
- charts;
- pivot tables;
- selection;
- workbook object model;
- arbitrary Office.js execution;
- существующие high-level spreadsheet tools.

Не использовать встроенный LLM/chat как основной runtime.

Цель — переиспользовать Excel-интеграцию и tool dispatcher, но вынести управление наружу через MCP.

### 3.2 `henrysouchien/excel-mcp`

Использовать как источник архитектуры transport/relay:

- MCP stdio server;
- relay;
- workbook sessions;
- connection management;
- communication между MCP server и Excel add-in;
- reconnect;
- multiple workbooks.

Не использовать его ограниченный Excel toolset как финальный API, если аналогичная операция уже лучше реализована в `open-excel`.

---

## 4. Основные архитектурные принципы

### 4.1 Excel должен быть live

MCP не должен редактировать `.xlsx` на диске через `openpyxl`, ExcelJS и аналогичные библиотеки.

Все основные действия должны выполняться **внутри открытого Excel через Office.js**.

### 4.2 Компактный набор high-level tools

Не создавать сотни узких MCP-команд.

Предпочтительный API:

```text
get_workbook_context
get_range
set_range
copy_range
modify_sheet
modify_structure
modify_object
find
execute_officejs
```

### 4.3 Escape hatch

Обязательный инструмент:

```text
execute_officejs
```

Он нужен для операций, которые пока не покрыты structured tools.

Structured tools должны использоваться по умолчанию.

`execute_officejs` — fallback для нестандартных задач.

### 4.4 Контекст должен быть управляемым

Нельзя автоматически отправлять агенту всю workbook.

Агент должен сначала получать компактную карту книги, а потом читать необходимые диапазоны.

### 4.5 Операции должны быть проверяемыми

После существенной записи MCP должен возвращать:

- workbook;
- sheet;
- affected range/object;
- summary;
- при возможности — before/after metadata;
- restore token или иной механизм rollback для потенциально опасных операций.

---

# 5. MCP API — MVP

## 5.1 `list_workbooks`

Возвращает все workbook, у которых открыт add-in и есть активная MCP session.

Пример:

```json
{
  "workbooks": [
    {
      "session": "abc123",
      "name": "model.xlsx",
      "active_sheet": "Revenue"
    }
  ]
}
```

---

## 5.2 `switch_workbook`

Переключает workbook target для последующих команд.

Input:

```json
{
  "session": "abc123"
}
```

---

## 5.3 `get_workbook_context`

Возвращает компактную карту текущей книги.

Пример:

```json
{
  "workbook": "model.xlsx",
  "active_sheet": "Revenue",
  "selection": "F12:M25",
  "sheets": [
    {
      "name": "Assumptions",
      "used_range": "A1:H40"
    },
    {
      "name": "Revenue",
      "used_range": "A1:Z200"
    }
  ],
  "tables": [],
  "charts": [],
  "pivot_tables": [],
  "named_ranges": []
}
```

Опционально:

```json
{
  "include_selection": true,
  "include_objects": true
}
```

Не возвращать тысячи ячеек автоматически.

---

## 5.4 `get_selection`

Возвращает:

- workbook;
- sheet;
- address;
- values;
- formulas;
- number formats;
- ключевое formatting metadata.

Пример:

```json
{
  "sheet": "Revenue",
  "address": "F12:M25",
  "values": [],
  "formulas": [],
  "number_formats": []
}
```

---

## 5.5 `get_range`

Основной инструмент чтения.

Input:

```json
{
  "sheet": "Revenue",
  "range": "F12:M25",
  "include": [
    "values",
    "formulas",
    "number_formats",
    "formatting"
  ]
}
```

Поддержать большие диапазоны через pagination/chunking.

Нельзя silently truncate данные.

При превышении лимита возвращать:

```json
{
  "truncated": true,
  "next_range": "F513:M1024"
}
```

---

## 5.6 `set_range`

Основной инструмент записи.

Должен поддерживать одновременно:

- values;
- formulas;
- number formats;
- formatting.

Пример:

```json
{
  "sheet": "Revenue",
  "range": "F12:M12",
  "formulas": [
    ["=F5*F8", "=G5*G8", "=H5*H8"]
  ]
}
```

Formatting:

```json
{
  "format": {
    "font": {
      "bold": true,
      "color": "#000000"
    },
    "fill": "#FFF2CC",
    "number_format": "#,##0",
    "horizontal_alignment": "right"
  }
}
```

Важно: formulas должны записываться через Office.js `Range.formulas` / соответствующий native API, а не как plain text.

---

## 5.7 `copy_range`

Нужен для правильного переноса Excel formulas с relative references.

Input:

```json
{
  "source": {
    "sheet": "Revenue",
    "range": "F12:F20"
  },
  "destination": {
    "sheet": "Revenue",
    "range": "G12:M20"
  },
  "mode": "all"
}
```

Modes:

```text
all
values
formulas
formats
```

При `all` использовать нативный Excel copy mechanism.

---

## 5.8 `modify_sheet`

Операции:

```text
create
rename
delete
activate
hide
unhide
```

Пример:

```json
{
  "action": "create",
  "name": "Scenario Analysis",
  "activate": true
}
```

---

## 5.9 `modify_structure`

Операции:

```text
insert_rows
delete_rows
insert_columns
delete_columns
hide_rows
unhide_rows
hide_columns
unhide_columns
set_row_height
set_column_width
autofit_rows
autofit_columns
freeze_panes
unfreeze_panes
merge
unmerge
```

Пример:

```json
{
  "action": "insert_columns",
  "sheet": "Revenue",
  "column": "F",
  "count": 3
}
```

---

## 5.10 `modify_object`

Единый tool для объектов Excel.

Типы:

```text
table
chart
pivot_table
named_range
conditional_format
data_validation
```

Actions зависят от типа:

```text
create
update
delete
```

Пример:

```json
{
  "object_type": "chart",
  "action": "create",
  "sheet": "Dashboard",
  "source_range": "Revenue!A1:M20",
  "chart_type": "line",
  "name": "RevenueTrend"
}
```

---

## 5.11 `find`

Поиск по workbook.

Минимум:

```text
value
formula
sheet
named_range
table
chart
format
error
```

Пример:

```json
{
  "type": "formula",
  "query": "VLOOKUP",
  "scope": "workbook"
}
```

---

## 5.12 `inspect_formula`

Input:

```json
{
  "sheet": "Revenue",
  "cell": "M42"
}
```

Output:

```json
{
  "formula": "=M10-M20-M30",
  "value": 124500,
  "precedents": [
    "M10",
    "M20",
    "M30"
  ],
  "error": null
}
```

Если Office.js API не позволяет полноценно получать precedents/dependents на Mac, реализовать доступную часть и явно указывать limitation.

---

## 5.13 `recalculate`

Минимальные режимы:

```text
workbook
full
```

Использовать Excel calculation engine.

---

## 5.14 `execute_officejs`

Fallback.

Input:

```json
{
  "code": "..."
}
```

Код выполняется внутри заранее подготовленного `Excel.run(async context => { ... })`.

Не давать произвольному коду доступ к Node/fs/network через этот tool.

Scope должен быть ограничен Office.js environment.

Возвращать сериализуемый результат.

---

# 6. Formatting API

`set_range` и `modify_object` должны поддерживать минимум:

```text
font name
font size
bold
italic
underline
font color

fill color

number format

horizontal alignment
vertical alignment
wrap text

borders

row height
column width
autofit
```

При возможности:

```text
conditional formatting
cell styles
indent
text orientation
```

---

# 7. Formulas

Это критическая часть.

Обязательно обеспечить:

- read formulas;
- write formulas;
- relative formula copy;
- fill down;
- fill right;
- formula preservation при structural changes;
- Excel-native recalculation;
- чтение computed values после записи.

Нельзя реализовывать формулы через текстовую запись `range.values`.

---

# 8. Charts

MVP:

- list charts;
- create chart;
- delete chart;
- change source range;
- change chart type;
- change title;
- move/resize chart.

Если `open-excel` уже реализует больше — сохранить существующую функциональность.

---

# 9. Pivot Tables

Если текущий OpenExcel execution layer поддерживает PivotTable через Office.js на Mac:

- list;
- create;
- inspect;
- refresh;
- modify source.

Если конкретный API unsupported на Excel for Mac, MCP должен возвращать explicit capability error, а не generic exception.

---

# 10. Active selection workflow

Критический UX-сценарий:

1. пользователь выделяет диапазон в Excel;
2. пишет агенту:

   > Посмотри выделенный блок. Здесь неправильно считается gross margin.

3. агент вызывает:

```text
get_selection
```

4. при необходимости читает связанные диапазоны;
5. исправляет формулы;
6. Excel мгновенно показывает результат.

Selection должен всегда относиться к **живому состоянию Excel**, а не к закэшированному состоянию MCP.

---

# 11. Multiple workbooks

Каждая открытая workbook с активным add-in получает отдельную session.

MCP должен уметь:

- list;
- switch;
- явно передавать workbook/session в tool call.

Нельзя полагаться только на «последнюю подключенную книгу».

---

# 12. Undo / rollback

Желательно перенести механизм restore tokens из `excel-mcp`.

Особенно для:

```text
set_range
delete_rows
delete_columns
delete_sheet
modify_object delete
```

Ответ write operation:

```json
{
  "success": true,
  "restore_token": "...",
  "undo_tool": "restore_operation"
}
```

Допустимо иметь универсальный:

```text
restore_operation
```

вместо большого количества restore tools.

Для rollback можно использовать:

- temporary very hidden sheet;
- object snapshots;
- native Excel undo, только если он надежно доступен через Office.js.

Предпочтительнее собственный детерминированный rollback.

---

# 13. Safety

Destructive actions:

```text
delete_sheet
delete_rows
delete_columns
large overwrite
object delete
```

должны:

1. возвращать preview, если `force=false`;
2. выполняться только при `force=true`;
3. по возможности создавать rollback snapshot.

Пример:

```json
{
  "requires_confirmation": true,
  "affected_range": "A:M",
  "summary": "Delete columns A:M on Revenue",
  "restore_supported": true
}
```

---

# 14. Performance

Не передавать большие sheets как огромный JSON.

Использовать:

- targeted range reads;
- CSV/table representation для больших диапазонов;
- pagination;
- max response size;
- selective formatting reads.

Целевой latency для обычных операций:

```text
read small range: < 1 s
write small range: < 1 s
selection: < 500 ms
```

Без жесткой гарантии, но архитектура не должна добавлять заметные искусственные задержки.

---

# 15. Context strategy

MCP не отвечает за долговременную память проекта.

Рекомендуемый project context:

## `MODEL.md`

Содержит:

- цель workbook;
- описание sheets;
- ключевые расчеты;
- naming conventions;
- formatting conventions;
- архитектурные решения.

Пример:

```md
# Workbook architecture

## Assumptions
Input parameters only.

Blue font = manual input.

## Revenue
Revenue = Customers × ARPU

Rows 20–35 = B2C
Rows 40–55 = B2B
```

## `DECISIONS.md`

Ключевые решения по модели.

## `CHANGELOG.md`

Крупные итерации.

Агент может сам обновлять эти файлы при существенных архитектурных изменениях.

Не логировать каждую мелкую правку.

---

# 16. Expected agent workflow

Пример:

```text
User:
Добавь сценарный анализ Base/Bull/Bear.

Agent:
1. reads MODEL.md
2. get_workbook_context
3. inspects Assumptions
4. inspects Revenue formulas
5. creates Scenario section
6. writes formulas
7. recalculates workbook
8. validates outputs
9. updates MODEL.md if architecture changed
```

Следующая команда:

```text
User:
Bull выглядит слишком оптимистично. Сделай +15% customers,
но ARPU оставь как Base.
```

Agent не должен заново исследовать весь workbook.

---

# 17. Repository structure

Предлагаемая структура нового проекта:

```text
excel-live-mcp/
├── README.md
├── LICENSE
├── package.json
├── mcp/
│   ├── server.ts
│   ├── tools.ts
│   ├── schemas.ts
│   ├── sessionManager.ts
│   └── transport.ts
├── relay/
│   ├── server.ts
│   └── protocol.ts
├── addin/
│   ├── manifest.xml
│   └── src/
│       ├── taskpane/
│       ├── bridge/
│       │   ├── dispatcher.ts
│       │   └── transport.ts
│       └── excel/
│           ├── ranges.ts
│           ├── sheets.ts
│           ├── objects.ts
│           ├── formatting.ts
│           └── officejs.ts
├── shared/
│   ├── protocol.ts
│   ├── types.ts
│   └── errors.ts
└── tests/
```

Если проще, допустимо начать с fork `open-excel` и добавить директории:

```text
mcp/
relay/
```

---

# 18. Protocol между MCP server и Add-in

Сообщение:

```json
{
  "id": "request-id",
  "session": "workbook-session",
  "tool": "get_range",
  "arguments": {
    "sheet": "Revenue",
    "range": "A1:M20"
  }
}
```

Ответ:

```json
{
  "id": "request-id",
  "ok": true,
  "result": {}
}
```

Ошибка:

```json
{
  "id": "request-id",
  "ok": false,
  "error": {
    "code": "RANGE_NOT_FOUND",
    "message": "..."
  }
}
```

---

# 19. Error model

Не возвращать наружу raw Office.js stack trace как единственный ответ.

Нормализовать ошибки:

```text
WORKBOOK_NOT_CONNECTED
WORKBOOK_NOT_FOUND
SHEET_NOT_FOUND
RANGE_INVALID
OBJECT_NOT_FOUND
API_NOT_SUPPORTED
OFFICEJS_ERROR
TIMEOUT
SESSION_DISCONNECTED
DESTRUCTIVE_CONFIRMATION_REQUIRED
```

Raw technical details можно прикладывать отдельным `details`.

---

# 20. Mac-first

Первая целевая платформа:

```text
macOS
Microsoft Excel Desktop
```

Вторая:

```text
Windows Excel Desktop
```

Третья:

```text
Excel Web
```

Не использовать COM как базовую архитектуру.

Использовать Office.js для кроссплатформенности.

---

# 21. Authentication / network

Для MVP bridge работает только локально:

```text
127.0.0.1
```

Не слушать внешний интерфейс по умолчанию.

Использовать случайный session secret/token между add-in и relay.

Не отправлять workbook data во внешние сервисы самостоятельно.

MCP server только передает данные MCP-клиенту, который уже отвечает за модель/LLM.

---

# 22. MVP acceptance criteria

MVP считается готовым, если на Mac можно:

1. открыть Excel;
2. открыть workbook;
3. включить add-in;
4. запустить MCP server;
5. подключить MCP к Codex;
6. попросить Codex:

   > Покажи список листов.

7. получить правильный результат;
8. выделить диапазон мышкой;
9. попросить:

   > Что сейчас выделено?

10. получить значения и formulas;
11. попросить:

   > В ячейке B10 поставь формулу `=SUM(B2:B9)`.

12. увидеть формулу и результат непосредственно в Excel;
13. попросить:

   > Протяни эту формулу вправо до M10.

14. увидеть корректные relative references;
15. попросить:

   > Сделай заголовок A1:M1 жирным, серый фон и autofit columns.

16. увидеть форматирование;
17. создать новый sheet;
18. создать chart;
19. переключиться между двумя одновременно открытыми workbook;
20. выполнить rollback хотя бы одной write operation.

---

# 23. Phase 2

После MVP:

- richer formatting;
- conditional formatting;
- data validation;
- tables API;
- chart editing;
- pivot APIs;
- formula dependency inspection;
- workbook audit;
- formula error detection;
- batch operations;
- persistent operation history;
- diff preview;
- screenshot/render integration;
- semantic workbook map;
- automatic MODEL.md synchronization.

---

# 24. Не делать в MVP

Не тратить время на:

- собственный chat UI;
- собственную LLM orchestration;
- хранение chat history;
- cloud backend;
- пользователей/аккаунты;
- billing;
- Windows COM;
- VBA automation;
- Power Query;
- DAX/Power Pivot;
- полноценный visual diff UI.

Основная цель MVP:

> **дать Codex надежный live API к открытому Excel на Mac.**

---

# 25. Первая задача для Codex

Начать с исследования двух репозиториев.

Codex должен:

1. клонировать `open-excel`;
2. клонировать `henrysouchien/excel-mcp`;
3. составить карту архитектуры обоих проектов;
4. найти:
   - Office.js execution layer в `open-excel`;
   - tool dispatcher;
   - transport/relay в `excel-mcp`;
   - session management;
5. определить минимальный набор файлов, который нужно переиспользовать;
6. предложить конкретную структуру нового проекта;
7. только после этого начать реализацию.

Не переписывать существующие Excel operations до проверки, что их нельзя переиспользовать.

---

# 26. Definition of Done

Результат проекта:

```text
Codex
  ↕ MCP
Excel Live MCP
  ↕ localhost
Office.js Add-in
  ↕
Excel for Mac
```

Пользователь может вести длинную интерактивную сессию:

```text
команда
→ изменение Excel
→ визуальная проверка
→ следующая команда
→ изменение Excel
→ ...
```

при этом Codex сохраняет полный доступ к:

- project folder;
- Markdown-документации;
- Git;
- исходным данным;
- скриптам;
- другим MCP;
- длинному проектному контексту.

Excel выступает как live execution environment, а не как единственный контейнер AI-агента.
