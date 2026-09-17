/**
 * Characterization-only boundary for the legacy open-excel escape hatch.
 *
 * This preserves the donor's observable Excel.run, final sync, fallback, and
 * JSON-cloning behavior without carrying over its native `new Function`
 * evaluator. There is deliberately no default runtime and this adapter is not
 * imported by the production taskpane or registered as a command handler.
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
  readonly #run: OfficeJsBatchRunner;
  readonly #runtime: LegacyOfficeJsRuntime;
  readonly #excelApi: typeof Excel;

  constructor(options: LegacyOfficeJsCharacterizationOptions) {
    this.#run = options.run;
    this.#runtime = options.runtime;
    this.#excelApi = options.excelApi;
  }

  async executeOfficeJs(code: string): Promise<unknown> {
    return this.#run(async (context) => {
      const result = await this.#runtime(code, this.#excelApi, context);
      await context.sync();
      return JSON.parse(JSON.stringify(result ?? { success: true })) as unknown;
    });
  }
}
