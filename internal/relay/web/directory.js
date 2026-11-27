(function (root) {
  'use strict';

  // Same ordering the relay uses: case-insensitive name, then id.
  function cmp(a, b) {
    const x = a.name.toLowerCase();
    const y = b.name.toLowerCase();
    if (x < y) return -1;
    if (x > y) return 1;
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  }

  // Directory merges several name-sorted, paged relay streams into one sorted,
  // de-duplicated stream. It only fetches a relay's next page when that relay's
  // buffer is empty and another item is needed.
  class Directory {
    constructor(relays, query, fetchPage, pageSize) {
      this.query = query || '';
      this.pageSize = pageSize || 48;
      this.fetchPage = fetchPage;
      this.streams = relays.map((base) => ({ base, buf: [], next: 0, done: false, error: null }));
      this.seen = new Map();
    }

    async _fill(s) {
      try {
        const page = await this.fetchPage(s.base, {
          limit: this.pageSize,
          offset: s.next,
          q: this.query,
        });
        if (!page || !Array.isArray(page.nodes)) throw new Error('bad response');
        const nodes = page.nodes.filter(
          (n) => n && typeof n.id === 'string' && typeof n.name === 'string'
        );
        s.buf.push(...nodes.map((n) => ({ ...n, description: String(n.description || '') })));
        if (page.nodes.length === 0 || !Number.isInteger(page.next) || page.next <= s.next) {
          s.done = true;
        } else {
          s.next = page.next;
        }
      } catch (e) {
        s.error = e;
        s.done = true;
      }
    }

    async nextBatch(n) {
      const fresh = [];
      const updated = [];
      while (fresh.length < n) {
        await Promise.all(
          this.streams.filter((s) => !s.done && s.buf.length === 0).map((s) => this._fill(s))
        );
        let best = null;
        for (const s of this.streams) {
          if (s.buf.length && (best === null || cmp(s.buf[0], best.buf[0]) < 0)) best = s;
        }
        if (best === null) break;
        const node = best.buf.shift();
        const existing = this.seen.get(node.id);
        if (existing) {
          if (!existing.relays.includes(best.base)) {
            existing.relays.push(best.base);
            updated.push(existing);
          }
        } else {
          const entry = { ...node, relays: [best.base] };
          this.seen.set(node.id, entry);
          fresh.push(entry);
        }
      }
      return {
        fresh,
        updated,
        exhausted: this.streams.every((s) => s.done && s.buf.length === 0),
        errors: this.streams.filter((s) => s.error).map((s) => ({ base: s.base, error: s.error })),
      };
    }
  }

  root.Directory = Directory;
  if (typeof module !== 'undefined' && module.exports) module.exports = { Directory, cmp };
})(typeof window !== 'undefined' ? window : globalThis);
