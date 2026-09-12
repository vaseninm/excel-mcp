/**
 * Minimal server-sent events parser.
 *
 * The browser `EventSource` cannot set an `Authorization` header, and every
 * relay endpoint requires a bearer credential, so the stream is read with
 * `fetch` and parsed here instead.
 */

export interface ServerSentEvent {
  /** Event name; SSE defaults to "message" when the stream omits it. */
  readonly event: string;
  /** Last event id seen for this event, or "" when absent. */
  readonly id: string;
  /** Concatenated data lines, without the trailing newline. */
  readonly data: string;
}

const defaultEventName = "message";

export class ServerSentEventParser {
  #buffer = "";
  #dataLines: string[] = [];
  #event = "";
  #id = "";
  /** Sticky across events, per the SSE spec's last-event-id semantics. */
  #lastID = "";

  /** Feeds a decoded chunk and returns every event it completed. */
  push(chunk: string): ServerSentEvent[] {
    this.#buffer += chunk;
    const events: ServerSentEvent[] = [];
    // A lone trailing "\r" may be the first half of a "\r\n": keep it buffered.
    while (true) {
      const match = /\r\n|\n|\r(?!$)/.exec(this.#buffer);
      if (!match) break;
      const line = this.#buffer.slice(0, match.index);
      this.#buffer = this.#buffer.slice(match.index + match[0].length);
      const completed = this.#line(line);
      if (completed) events.push(completed);
    }
    return events;
  }

  #line(line: string): ServerSentEvent | null {
    if (line === "") return this.#dispatch();
    // A leading colon marks a comment, commonly used as a keep-alive.
    if (line.startsWith(":")) return null;

    const separator = line.indexOf(":");
    const field = separator === -1 ? line : line.slice(0, separator);
    let value = separator === -1 ? "" : line.slice(separator + 1);
    if (value.startsWith(" ")) value = value.slice(1);

    switch (field) {
      case "event":
        this.#event = value;
        break;
      case "data":
        this.#dataLines.push(value);
        break;
      case "id":
        // The spec ignores an id containing NUL.
        if (!value.includes("\0")) this.#id = value;
        break;
      default:
        // "retry" and unknown fields carry no meaning for this transport.
        break;
    }
    return null;
  }

  #dispatch(): ServerSentEvent | null {
    const dataLines = this.#dataLines;
    const event = this.#event || defaultEventName;
    if (this.#id !== "") this.#lastID = this.#id;
    const id = this.#lastID;
    this.#dataLines = [];
    this.#event = "";
    this.#id = "";
    // A block with no data lines is not an event.
    if (dataLines.length === 0) return null;
    return { event, id, data: dataLines.join("\n") };
  }
}

/** Parses an SSE body stream into events. */
export async function* readServerSentEvents(
  body: ReadableStream<Uint8Array>,
  signal?: AbortSignal,
): AsyncGenerator<ServerSentEvent> {
  const parser = new ServerSentEventParser();
  const decoder = new TextDecoder();
  const reader = body.getReader();
  try {
    while (true) {
      if (signal?.aborted) return;
      const { done, value } = await reader.read();
      if (done) return;
      for (const event of parser.push(decoder.decode(value, { stream: true }))) {
        yield event;
      }
    }
  } finally {
    reader.releaseLock();
  }
}
