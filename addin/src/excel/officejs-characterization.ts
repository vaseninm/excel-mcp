/**
 * Test-only description of how an unrestricted Office.js escape hatch orders
 * its work. It evaluates nothing itself: the caller supplies the runtime. The
 * published tool uses the restricted interpreter, never this module.
 */
export type LegacyOfficeJsRuntime = (
  code: string,
  excelApi: typeof Excel,
  context: Excel.RequestContext,
) => Promise<unknown>;

export type OfficeJsBatchRunner = <T>(
  batch: (context: Excel.RequestContext) => Promise<T>,
) => Promise<T>;

export interface LegacyOfficeJsCharacterizationOptions {
  readonly run: OfficeJsBatchRunner;
  readonly runtime: LegacyOfficeJsRuntime;
  readonly excelApi: typeof Excel;
}

export class LegacyOfficeJsCharacterizationAdapter {
  readonly #options: LegacyOfficeJsCharacterizationOptions;

  constructor(options: LegacyOfficeJsCharacterizationOptions) {
    this.#options = options;
  }

  executeOfficeJs(code: string): Promise<unknown> {
    const { run, runtime, excelApi } = this.#options;
    return run(async (context) => {
      const outcome = await runtime(code, excelApi, context);
      // Queued work reaches Excel even when the result cannot be serialized.
      await context.sync();
      return outcome === undefined || outcome === null ? { success: true } : asPlainJson(outcome);
    });
  }
}

function asPlainJson(value: unknown): unknown {
  return JSON.parse(JSON.stringify(value));
}
