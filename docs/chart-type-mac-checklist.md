# Chart types: Excel for Mac verification checklist

The adapter recognizes the 81 native `Excel.ChartType` names below. Recognition is
not proof that a particular Excel for Mac build can create or update that type,
or that an arbitrary source range has the right shape. Keep task 11.6 open until
the supported field variants and object actions are fully checked.

For each type, verify creation from a suitable source, the returned native type
and unique chart identity, listing, update of type/source/title/position/size
where supported, delete preview without mutation (`restore_supported: false`),
and confirmed delete. For a rejected update, compare the chart before and after
the error; `API_NOT_SUPPORTED` or `INVALID_ARGUMENTS` must not mutate it.

Legend: `[x]` means **create** passed in a live disposable Mac workbook; an
unchecked item is not yet verified, not necessarily unsupported. Existing
evidence is in [object-capability-matrix.md](../tests/e2e/object-capability-matrix.md).
The 2026-09-26 run on Excel 16.113.2 verified `Line`, `ColumnClustered` and
`Waterfall` creation. On that build, updating an existing chart to `Waterfall`
returns `API_NOT_SUPPORTED` before mutation; creation remains available.
The 2026-09-27 sample on the same Excel build verified creation, list, preview,
and confirmed delete for ten more types. Six of their type updates passed;
four returned `OFFICEJS_ERROR` without an observed change to chart metadata.
This is a deliberately varied sample, not a statistical estimate for all 81.

## Column and bar

- [x] ColumnClustered
- [ ] ColumnStacked
- [ ] ColumnStacked100
- [ ] 3DColumnClustered
- [ ] 3DColumnStacked
- [ ] 3DColumnStacked100
- [ ] BarClustered
- [x] BarStacked
- [ ] BarStacked100
- [ ] 3DBarClustered
- [ ] 3DBarStacked
- [ ] 3DBarStacked100
- [ ] CylinderColClustered
- [ ] CylinderColStacked
- [ ] CylinderColStacked100
- [ ] CylinderBarClustered
- [ ] CylinderBarStacked
- [ ] CylinderBarStacked100
- [ ] CylinderCol
- [ ] ConeColClustered
- [ ] ConeColStacked
- [ ] ConeColStacked100
- [ ] ConeBarClustered
- [ ] ConeBarStacked
- [ ] ConeBarStacked100
- [ ] ConeCol
- [ ] PyramidColClustered
- [ ] PyramidColStacked
- [ ] PyramidColStacked100
- [ ] PyramidBarClustered
- [ ] PyramidBarStacked
- [ ] PyramidBarStacked100
- [ ] PyramidCol
- [ ] 3DColumn

## Line, area and scatter

- [x] Line
- [ ] LineStacked
- [ ] LineStacked100
- [ ] LineMarkers
- [ ] LineMarkersStacked
- [ ] LineMarkersStacked100
- [ ] 3DLine
- [x] Area
- [ ] AreaStacked
- [ ] AreaStacked100
- [ ] 3DArea
- [ ] 3DAreaStacked
- [ ] 3DAreaStacked100
- [x] XYScatter
- [ ] XYScatterSmooth
- [ ] XYScatterSmoothNoMarkers
- [ ] XYScatterLines
- [ ] XYScatterLinesNoMarkers

## Pie, doughnut, radar and surface

- [x] Pie
- [ ] PieOfPie
- [ ] PieExploded
- [ ] 3DPie
- [ ] 3DPieExploded
- [ ] BarOfPie
- [x] Doughnut
- [ ] DoughnutExploded
- [x] Radar
- [ ] RadarMarkers
- [ ] RadarFilled
- [ ] Surface
- [ ] SurfaceWireframe
- [ ] SurfaceTopView
- [ ] SurfaceTopViewWireframe

## Bubble and stock

- [ ] Bubble
- [ ] Bubble3DEffect
- [ ] StockHLC
- [ ] StockOHLC
- [ ] StockVHLC
- [ ] StockVOHLC

## Statistical and hierarchy

- [x] Histogram
- [x] Boxwhisker
- [ ] Pareto
- [ ] RegionMap
- [x] Treemap
- [x] Waterfall
- [ ] Sunburst
- [x] Funnel

## Current ten-type sample

The 2026-09-27 run used a new unsaved `Книга7` on Excel for Mac
16.113.2 (26092012). `TestChartTypeSampleMac` ran through MCP → relay →
Add-in → Excel with category/value data for most types, numeric X/Y for
`XYScatter`, and a numeric-only column for `Histogram` and `Boxwhisker`.

| Type | Create/list/preview/delete | Update from Line | Error left chart unchanged |
| --- | --- | --- | --- |
| BarStacked | PASS | PASS | — |
| Pie | PASS | PASS | — |
| XYScatter | PASS | PASS | — |
| Area | PASS | PASS | — |
| Doughnut | PASS | PASS | — |
| Radar | PASS | PASS | — |
| Histogram | PASS | `OFFICEJS_ERROR` | PASS: list metadata unchanged |
| Boxwhisker | PASS | `OFFICEJS_ERROR` | PASS: list metadata unchanged |
| Treemap | PASS | `OFFICEJS_ERROR` | PASS: list metadata unchanged |
| Funnel | PASS | `OFFICEJS_ERROR` | PASS: list metadata unchanged |

The diagnostic was repeated on 2026-09-27 in disposable `Книга8`, again on
Excel 16.113.2. `TestDirectChartTypeOfficeJsProbeMac` bypassed the chart
adapter and issued only `chart.chartType = target; await context.sync()` in
Office.js. For each of the four types, the host itself returned
`RichApi.Error` with `code: InvalidArgument` and
`debugInfo.errorLocation: Chart.chartType`; the chart remained `Line`.
Calling `setData` and syncing before the setter made no difference. The
control `Line` → `Pie` succeeded in both variants. All temporary charts were
deleted. Thus the adapter's metadata loads and batching are not the source
of this failure on this Mac build. The adapter still reports `OFFICEJS_ERROR`;
how to represent this host limitation in the public API requires a separate
product decision. Creation remains supported, and no product behavior changed
in this probe.
