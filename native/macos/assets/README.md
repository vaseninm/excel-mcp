# Excel MCP application icon

Owner clarified the selection with an image on 2026-11-01: **Лист и мост**,
an ivory tile with a green spreadsheet sheet and an interlocking connection.
Use `02-sheet-bridge.png` from the concept directory, irrespective of image
completion order or the earlier numbered text list. The dark icon was an
intermediate selection and is superseded.

- `ExcelMCP.png` is the unmodified selected generated source, with alpha intact.
- `ExcelMCP.icns` contains native standard/Retina sizes, including 1024 pixels.
- Source concept and built-in image_gen prompt:
  [concepts-v1](../../../docs/design/app-icon/concepts-v1/README.md).

The native resource was produced using macOS `sips` resizing and `iconutil`
packaging. These operations only prepare sizes/formats of the selected image.
The package copies the resource into each architecture, references it through
`CFBundleIconFile`, and includes it in checksums and signing-source validation.
No installed application or icon cache is modified by the package command.
