const test = require('node:test');
const assert = require('node:assert/strict');
const { Directory } = require('../internal/relay/web/directory.js');

const mk = (id, name, description = '') => ({ id, name, description });

function makeFetch(data, calls) {
  return async (base, { limit, offset, q }) => {
    calls.push({ base, limit, offset, q });
    if (data[base] instanceof Error) throw data[base];
    let all = data[base];
    if (q) all = all.filter((n) => n.name.toLowerCase().includes(q.toLowerCase()));
    const nodes = all.slice(offset, offset + limit);
    const end = offset + nodes.length;
    return { nodes, total: all.length, next: end < all.length ? end : null };
  };
}

async function drain(dir, batch) {
  const fresh = [];
  for (let i = 0; i < 100; i++) {
    const r = await dir.nextBatch(batch);
    fresh.push(...r.fresh);
    if (r.exhausted) return fresh;
  }
  throw new Error('never exhausted');
}

test('merges sorted streams, de-duplicates and records every relay', async () => {
  const data = {
    A: [mk('a1', 'alpha'), mk('c1', 'charlie'), mk('e1', 'echo')],
    B: [mk('b1', 'bravo'), mk('c1', 'charlie'), mk('d1', 'delta')],
  };
  const dir = new Directory(['A', 'B'], '', makeFetch(data, []), 1);
  const all = await drain(dir, 2);
  assert.deepEqual(all.map((n) => n.id), ['a1', 'b1', 'c1', 'd1', 'e1']);
  assert.deepEqual([...dir.seen.get('c1').relays].sort(), ['A', 'B']);
  assert.deepEqual(dir.seen.get('a1').relays, ['A']);
});

test('only fetches what a batch needs', async () => {
  const big = Array.from({ length: 1000 }, (_, i) => mk('id' + String(i).padStart(4, '0'), 'n' + String(i).padStart(4, '0')));
  const calls = [];
  const dir = new Directory(['A'], '', makeFetch({ A: big }, calls), 48);
  const r = await dir.nextBatch(10);
  assert.equal(r.fresh.length, 10);
  assert.equal(r.exhausted, false);
  assert.equal(calls.length, 1);
  assert.deepEqual(calls[0], { base: 'A', limit: 48, offset: 0, q: '' });
  await dir.nextBatch(48);
  assert.equal(calls.length, 2);
  assert.equal(calls[1].offset, 48);
});

test('an unreachable relay is reported without breaking the others', async () => {
  const data = { A: [mk('a1', 'alpha'), mk('a2', 'bravo')], B: new Error('down') };
  const dir = new Directory(['A', 'B'], '', makeFetch(data, []), 10);
  const r = await dir.nextBatch(10);
  assert.deepEqual(r.fresh.map((n) => n.id), ['a1', 'a2']);
  assert.equal(r.errors.length, 1);
  assert.equal(r.errors[0].base, 'B');
  assert.equal(r.exhausted, true);
});

test('the search query is sent to every relay', async () => {
  const calls = [];
  const data = { A: [mk('a1', 'Odin')], B: [mk('b1', 'Freya'), mk('b2', 'odin hall')] };
  const dir = new Directory(['A', 'B'], 'odin', makeFetch(data, calls), 10);
  const all = await drain(dir, 10);
  assert.deepEqual(all.map((n) => n.id), ['a1', 'b2']);
  assert.ok(calls.length >= 2 && calls.every((c) => c.q === 'odin'));
});

test('an exhausted directory makes no further requests', async () => {
  const calls = [];
  const dir = new Directory(['A'], '', makeFetch({ A: [mk('a1', 'alpha')] }, calls), 10);
  await drain(dir, 5);
  const before = calls.length;
  const r = await dir.nextBatch(5);
  assert.equal(r.fresh.length, 0);
  assert.equal(r.exhausted, true);
  assert.equal(calls.length, before);
});

test('no relays means an empty, exhausted directory', async () => {
  const r = await new Directory([], '', makeFetch({}, []), 10).nextBatch(5);
  assert.deepEqual(r.fresh, []);
  assert.equal(r.exhausted, true);
});

test('malformed relay responses are treated as an error', async () => {
  const fetchPage = async () => ({ nodes: 'nope', next: null });
  const r = await new Directory(['A'], '', fetchPage, 10).nextBatch(5);
  assert.equal(r.errors.length, 1);
  assert.equal(r.exhausted, true);
});
