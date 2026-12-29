const quickMaxMs = 1500;
const quickPeriodMs = 60_000;

/**
 * Pauses between attempts to reach a relay that does not answer. A restarted
 * service is back within seconds, so the first minute is checked often; a
 * longer outage is checked ever more rarely.
 */
export class OutageBackoff {
  readonly #baseMs: number;
  readonly #maxMs: number;
  #attempts = 0;
  #waited = 0;
  #slow = 0;

  constructor(baseMs: number, maxMs: number) {
    this.#baseMs = baseMs;
    this.#maxMs = maxMs;
  }

  reset(): void {
    this.#attempts = 0;
    this.#waited = 0;
    this.#slow = 0;
  }

  next(): number {
    const delay =
      this.#waited < quickPeriodMs
        ? Math.min(this.#baseMs * 2 ** Math.min(this.#attempts++, 10), quickMaxMs, this.#maxMs)
        : Math.min(quickMaxMs * 2 ** Math.min(++this.#slow, 10), this.#maxMs);
    this.#waited += delay;
    return delay;
  }
}
