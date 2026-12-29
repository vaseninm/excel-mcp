## Purpose

Определяет единый MCP-контракт для изменения структуры workbook и управления поддерживаемыми объектами Excel с учетом возможностей Excel for Mac.

## ADDED Requirements

### Requirement: Управление листами
Инструмент `modify_sheet` SHALL поддерживать операции create, rename, delete, activate, hide и unhide над явно указанным листом.

Инструмент SHALL публиковаться через `tools/list` обычного и managed MCP CLI. Исполняющие действия SHALL требовать `operation_id` и использовать явную либо выбранную только этим MCP-соединением workbook session. Удаление без `force: true` SHALL возвращать предпросмотр с `restore_supported: false` без изменения книги.

#### Scenario: Создание листа через опубликованный MCP
- **WHEN** клиент обнаруживает `modify_sheet` через `tools/list`, выбирает книгу и вызывает create с уникальным именем и `operation_id`
- **THEN** команда проходит schema validation и направляется в выбранную книгу через существующий Add-in handler

#### Scenario: Создание и активация листа
- **WHEN** клиент создает лист с уникальным именем и `activate: true`
- **THEN** лист появляется в текущей workbook и становится активным

### Requirement: Управление строками и столбцами
Инструмент `modify_structure` SHALL поддерживать insert/delete/hide/unhide для строк и столбцов, set row height, set column width, autofit rows/columns, freeze/unfreeze panes и merge/unmerge.

#### Scenario: Вставка столбцов
- **WHEN** клиент вставляет три столбца перед столбцом `F`
- **THEN** Excel выполняет нативное структурное изменение и ответ указывает итоговую затронутую область

#### Scenario: Настройка представления
- **WHEN** клиент фиксирует panes и выполняет autofit для указанного диапазона
- **THEN** изменения немедленно видны в открытой workbook

### Requirement: Единое управление объектами
Инструмент `modify_object` SHALL принимать `object_type` и `action` и SHALL поддерживать create, update и delete там, где операция доступна для tables, charts, pivot tables, named ranges, conditional formatting и data validation.

#### Scenario: Создание поддерживаемого объекта
- **WHEN** клиент передает валидные параметры create для поддерживаемого типа объекта
- **THEN** объект создается в указанной workbook и ответ возвращает его стабильное имя или идентификатор

### Requirement: Chart operations MVP
Для charts система SHALL поддерживать list, create, delete, изменение source range, chart type и title, а также move и resize.

#### Scenario: Создание chart
- **WHEN** клиент создает line chart из `Revenue!A1:M20` на листе `Dashboard`
- **THEN** chart появляется на указанном листе и доступен в последующем списке объектов

#### Scenario: Изменение chart
- **WHEN** клиент меняет title, source range или размеры существующего chart
- **THEN** Excel применяет изменение к указанному chart без создания дубликата

### Requirement: Capability-aware PivotTable behavior
Система SHALL выполнять поддерживаемые текущим Office.js for Mac операции list, create, inspect, refresh и modify source для PivotTable, а неподдерживаемую операцию SHALL завершать `API_NOT_SUPPORTED` с указанием ограничения.

#### Scenario: Неподдерживаемая PivotTable operation
- **WHEN** клиент запрашивает PivotTable operation, отсутствующую в текущем Excel for Mac API
- **THEN** система возвращает `API_NOT_SUPPORTED` и не маскирует ограничение generic Office.js error

### Requirement: Отсутствующий объект или лист
Операции над неизвестным листом или объектом SHALL возвращать `SHEET_NOT_FOUND` или `OBJECT_NOT_FOUND` и MUST NOT создавать неявную замену.

#### Scenario: Неизвестный chart
- **WHEN** клиент пытается обновить chart с несуществующим именем
- **THEN** система возвращает `OBJECT_NOT_FOUND` и не изменяет другие charts
