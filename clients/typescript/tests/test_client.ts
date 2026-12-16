import * as assert from 'assert';
import { ZygoteClient, HarnessError } from '../src/client';

async function runTests() {
    // We cannot easily intercept process.stdout synchronously in a simple Node test
    // without mocking `process.stdout.write`.
    const originalWrite = process.stdout.write.bind(process.stdout);

    let sentMsg: any = null;
    (process.stdout as any).write = (chunk: string | Uint8Array, cb?: any) => {
        try {
            sentMsg = JSON.parse(chunk.toString());
        } catch (e) {}
        return true;
    };

    const client = new ZygoteClient();

    // 1. Test effect
    const effectPromise = client.effect('model', 'prompt-1', new Uint8Array([104, 101, 108, 108, 111])); // "hello"

    // Simulate Zygote response on stdin
    process.stdin.emit('data', JSON.stringify({
        jsonrpc: '2.0',
        id: 1,
        result: { value: Buffer.from('world').toString('base64') }
    }) + '\n');

    const res = await effectPromise;
    assert.strictEqual(Buffer.from(res).toString(), 'world');
    assert.strictEqual(sentMsg.method, 'effect');
    assert.strictEqual(sentMsg.params.op, 'model');
    assert.strictEqual(sentMsg.params.key, 'prompt-1');
    assert.strictEqual(sentMsg.params.value, Buffer.from('hello').toString('base64'));

    // 2. Test error
    const stepPromise = client.step('step-1');

    process.stdin.emit('data', JSON.stringify({
        jsonrpc: '2.0',
        id: 2,
        error: { code: -32600, message: 'divergence: effect mismatch' }
    }) + '\n');

    try {
        await stepPromise;
        assert.fail('Expected HarnessError');
    } catch (e: any) {
        assert.strictEqual(e.code, -32600);
        assert.ok(e.message.includes('divergence'));
    }

    client.close();

    // 3. Test handshake, actor, parentId, and EOF rejection using PassThrough streams
    const { PassThrough } = await import('stream');
    const inStream = new PassThrough();
    const outStream = new PassThrough();
    const sent: any[] = [];
    outStream.on('data', (chunk) => {
        for (const line of chunk.toString().split('\n')) {
            if (line.trim()) sent.push(JSON.parse(line));
        }
    });

    const c2 = new ZygoteClient(inStream, outStream);
    const hsPromise = c2.handshake(1);
    inStream.write(JSON.stringify({ jsonrpc: '2.0', id: 1, result: { version: 1 } }) + '\n');
    const ver = await hsPromise;
    assert.strictEqual(ver, 1);
    assert.strictEqual(sent[0].method, 'handshake');

    const stepActorPromise = c2.step('sub', 'worker-a', 0);
    inStream.write(JSON.stringify({ jsonrpc: '2.0', id: 2, result: { match: true } }) + '\n');
    await stepActorPromise;
    assert.strictEqual(sent[1].params.actor, 'worker-a');
    assert.strictEqual(sent[1].params.parent_id, 0);

    // 4. EOF must reject pending promises rather than hanging forever
    const pendingOnEOF = c2.effect('model', 'k-eof', new Uint8Array([1]), 'worker-a');
    inStream.end();
    let eofRejected = false;
    try {
        await pendingOnEOF;
    } catch (e: any) {
        eofRejected = /EOF|closed/i.test(e.message);
    }
    assert.ok(eofRejected, 'Expected pending request to reject on stream EOF');

    // Restore stdout
    process.stdout.write = originalWrite;
    console.log("All TS tests passed.");
}

runTests().catch(e => {
    console.error(e);
    process.exit(1);
});
