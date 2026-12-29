import { executeRestrictedOfficeJs } from "../excel/officejs-script-executor";
import {
  type OFFICEJS_SCRIPT_BUDGETS,
  OfficeJsScriptBudget,
} from "../excel/officejs-script-interpreter";
import type { PlainScriptValue } from "../excel/officejs-script-values";

/** Only bundled when the explicit Mac integration build flag is enabled. */
const syncProbeMarker = "/* excel-live-mcp-test-final-sync-delay */";
const chartProbeMarker = "/* excel-live-mcp-test-chart-type-direct-v1 */ return null;";
const syncDelayMs = 4_000;
const deadlineMs = 1_500;

export function executeOfficeJsSyncIntegrationProbe(source: string) {
  if (
    import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_CHART_PROBE === "1" &&
    source === chartProbeMarker
  ) {
    return runDirectChartTypeProbe();
  }
  if (!source.startsWith(syncProbeMarker)) return executeRestrictedOfficeJs(source);

  return executeRestrictedOfficeJs(source, {
    budget: new OfficeJsScriptBudget({
      limits: { deadlineMs } as unknown as Partial<typeof OFFICEJS_SCRIPT_BUDGETS>,
    }),
    run: (batch) =>
      Excel.run((realContext) => {
        const delayedContext = new Proxy(realContext, {
          get(target, property) {
            if (property === "sync") {
              return async () => {
                await new Promise<void>((resolve) => setTimeout(resolve, syncDelayMs));
                return target.sync();
              };
            }
            return Reflect.get(target, property, target);
          },
        });
        return batch(delayedContext);
      }),
  });
}

/** Fixed, integration-only diagnostic: no submitted JavaScript is evaluated. */
async function runDirectChartTypeProbe() {
  const cases = [
    { target: "Pie", source: "AG200:AH205" },
    { target: "Histogram", source: "AM200:AM205" },
    { target: "Boxwhisker", source: "AM200:AM205" },
    { target: "Treemap", source: "AG200:AH205" },
    { target: "Funnel", source: "AG200:AH205" },
  ] as const;
  const results: PlainScriptValue[] = [];
  for (const [index, candidate] of cases.entries()) {
    for (const variant of ["type_only", "set_data_then_type"] as const) {
      const name = `McpDirect${Date.now()}${index}${variant === "type_only" ? "A" : "B"}`;
      const outcome: Record<string, PlainScriptValue> = {
        target: candidate.target,
        variant,
        create: "not_attempted",
        update: "not_attempted",
        observed_type: "not_read",
        cleanup: "not_attempted",
      };
      try {
        await Excel.run(async (context) => {
          context.workbook.load("name");
          await context.sync();
          if (context.workbook.name !== "Книга8") {
            throw new Error(`Unexpected workbook: ${context.workbook.name}`);
          }
          const sheet = context.workbook.worksheets.getActiveWorksheet();
          const chart = sheet.charts.add("Line", sheet.getRange(candidate.source));
          chart.name = name;
          await context.sync();
        });
        outcome.create = "ok";
        try {
          await Excel.run(async (context) => {
            const sheet = context.workbook.worksheets.getActiveWorksheet();
            const chart = sheet.charts.getItem(name);
            if (variant === "set_data_then_type") {
              chart.setData(sheet.getRange(candidate.source));
              await context.sync();
            }
            chart.chartType = candidate.target;
            await context.sync();
          });
          outcome.update = "ok";
        } catch (error) {
          outcome.update = describeChartProbeError(error);
        }
        try {
          await Excel.run(async (context) => {
            const chart = context.workbook.worksheets.getActiveWorksheet().charts.getItem(name);
            chart.load("chartType");
            await context.sync();
            outcome.observed_type = chart.chartType;
          });
        } catch (error) {
          outcome.observed_type = describeChartProbeError(error);
        }
      } catch (error) {
        outcome.create = describeChartProbeError(error);
      } finally {
        try {
          await Excel.run(async (context) => {
            context.workbook.worksheets.getActiveWorksheet().charts.getItem(name).delete();
            await context.sync();
          });
          outcome.cleanup = "ok";
        } catch (error) {
          outcome.cleanup = describeChartProbeError(error);
        }
      }
      results.push(outcome);
    }
  }
  const result = { probe: "direct_chart_type_v1", results };
  return { result, result_bytes: new TextEncoder().encode(JSON.stringify(result)).length };
}

function describeChartProbeError(error: unknown): Record<string, string> {
  const value = error as {
    name?: unknown;
    code?: unknown;
    message?: unknown;
    debugInfo?: { errorLocation?: unknown };
  };
  const result: Record<string, string> = {};
  for (const [key, field] of [
    ["name", value?.name],
    ["code", value?.code],
    ["message", value?.message],
    ["location", value?.debugInfo?.errorLocation],
  ] as const) {
    if (typeof field === "string") result[key] = field.slice(0, 300);
  }
  return result;
}
