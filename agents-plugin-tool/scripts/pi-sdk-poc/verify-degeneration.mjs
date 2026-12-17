// Exercise the audited SDK bundle through verify.mjs's loopback provider and
// shared mux. These are cancellation/restore boundary tests; Go runner tests
// own detector policy, grace expiry, admission and the one-retry budget.
import assert from "node:assert/strict";
import { waitUntil } from "../../internal/wstestutil/js/testwait.mjs";

const restore = "ws_restore_checkpoint";

function texts(messages, role) {
  return messages.filter(message => message.role === role)
    .map(message => message.content.filter(block => block.type === "text").map(block => block.text).join(""));
}

function watchResponse(res) {
  const evidence = { res, responseClosed: false, socketClosed: false };
  res.once("close", () => { evidence.responseClosed = true; });
  res.socket.once("close", () => { evidence.socketClosed = true; });
  return evidence;
}

export async function verifyDegeneration({ slots, start, answer }) {
  const [a, b] = slots;
  for (const ladder of ["L1", "L2"]) {
    for (const segment of ["text", "thinking"]) {
      const label = ladder + " " + segment;
      const task = "degeneration-" + ladder + "-" + segment;
      const attemptPrompt = task + "-" + a.tag;
      const priorPrompts = ["checkpoint-first-" + a.tag, "checkpoint-second-" + a.tag];
      const priorReplies = ["prior-first-" + a.tag, "prior-second-" + a.tag];
      const failedPayload = "FAILED_ATTEMPT_" + task + " " + "</parameter>و".repeat(512);
      const siblingPrompt = "checkpoint-sibling-" + b.tag;
      const siblingReply = "sibling-survived-" + b.tag;
      const retryReply = "clean-retry-" + a.tag;
      const requests = [];
      let offender, sibling, retry = false;
      a.serveDegeneration = (_req, res, context) => {
        requests.push(context);
        const prompt = context.messages.at(-1).content[0].text;
        const prior = priorPrompts.indexOf(prompt);
        if (prior >= 0) return answer(res, priorReplies[prior]);
        assert.equal(prompt, attemptPrompt);
        if (retry) {
          // Inspect what the real SDK actually sends to the next provider,
          // including exact prompt multiplicity and every previous answer.
          assert.deepEqual(texts(context.messages, "user"), [...priorPrompts, attemptPrompt]);
          assert.deepEqual(texts(context.messages, "assistant"), priorReplies);
          assert.ok(!JSON.stringify(context).includes("FAILED_ATTEMPT_"));
          assert.ok(!JSON.stringify(context).includes("</parameter>"));
          return answer(res, retryReply);
        }
        assert.equal(offender, undefined, "Unexpected automatic provider retry");
        offender = watchResponse(res);
        res.writeHead(200, { "content-type": "text/event-stream" });
        // Leave the response unfinished. Only SDK cancellation may close it;
        // there is no server-side done/end or timer that could mask a leak.
        const midpoint = Math.floor(failedPayload.length / 2);
        for (const event of [
          { type: "start" },
          { type: segment + "_start", contentIndex: 0 },
          { type: segment + "_delta", contentIndex: 0, delta: failedPayload.slice(0, midpoint) },
          { type: segment + "_delta", contentIndex: 0, delta: failedPayload.slice(midpoint) },
        ]) res.write("data: " + JSON.stringify(event) + "\n\n");
      };
      b.serveDegeneration = (_req, res, context) => {
        assert.equal(context.messages.at(-1).content[0].text, siblingPrompt);
        assert.equal(sibling, undefined, "Unexpected sibling provider retry");
        sibling = watchResponse(res);
      };

      const host = start("--mux");
      let active = a;
      try {
        const [info] = await Promise.all(slots.map(slot => host.open(slot, ["-nbt"])));
        for (const [index, prompt] of priorPrompts.entries()) {
          const id = host.command(a, "prompt", { message: prompt });
          const events = await host.collect(a, new Map([[id, "prompt"]]));
          assert.ok(events.some(event => event.message?.stopReason === "stop" &&
            texts([event.message], "assistant")[0] === priorReplies[index]));
        }
        const baseline = await host.rpc(a, "get_messages");
        assert.deepEqual(texts(baseline.messages, "user"), priorPrompts);
        assert.deepEqual(texts(baseline.messages, "assistant"), priorReplies);

        // Prove both HTTP requests are concurrently live before cancellation.
        const siblingId = host.command(b, "prompt", { message: siblingPrompt });
        await waitUntil(label + " sibling provider entered", () => sibling !== undefined);
        await host.collect(b, new Map([[siblingId, "prompt"]]), false);
        const attemptId = host.command(a, "prompt", { message: attemptPrompt });
        let checkpoint, partial = "";
        while (!checkpoint || partial !== failedPayload) {
          const event = await host.next(a);
          if (event.type === "response") {
            assert.equal(event.id, attemptId);
            assert.equal(event.command, "prompt");
            assert.equal(event.data.disposition, "started");
            checkpoint = event.data.wsCheckpoint;
            assert.ok(checkpoint, "Successful real prompt did not provide a checkpoint");
            assert.equal(checkpoint.sessionId, info.sessionId);
            assert.equal(typeof checkpoint.leafId, "string", "Checkpoint lost prior history");
          }
          const delta = event.assistantMessageEvent;
          if (delta?.type === segment + "_delta") partial += delta.delta;
          assert.notEqual(event.type, "agent_settled", "Fixture ended before cancellation");
        }
        assert.ok(offender && !offender.responseClosed && !offender.res.writableEnded);
        assert.ok(!sibling.responseClosed && !sibling.res.writableEnded);

        if (ladder === "L1") {
          const events = await host.collect(a, new Map([[host.command(a, "abort"), "abort"]]));
          assert.ok(events.some(event => event.type === "agent_settled"));
          assert.ok(events.some(event => event.type === "message_end" && event.message?.stopReason === "aborted"));
          const dirty = await host.rpc(a, "get_messages");
          assert.deepEqual(texts(dirty.messages, "user"), [...priorPrompts, attemptPrompt]);
        } else {
          // Bypass L1 to exercise the real Child.close abort/dispose seam on
          // an actively streaming SDK instance, rather than a mock disposal.
          host.send(a, "close");
          // The partial delta barrier has drained ordinary output. Child.close
          // suppresses further events and emits exit only after disposal.
          assert.equal((await host.next(a, "exit")).code, 0);
          active = { ...a, id: "restored-" + task };
          const reopened = await host.open(active, ["-nbt", "--session", info.sessionFile]);
          assert.equal(reopened.sessionId, info.sessionId);
        }
        await waitUntil(label + " provider SSE response and socket cancelled", () =>
          offender.responseClosed && offender.socketClosed);
        assert.equal(offender.res.writableEnded, false, "Fixture ended the SSE response itself");
        // A round trip proves the shared host still serves the held sibling;
        // checking an empty event queue or waiting a fixed interval cannot.
        assert.equal((await host.rpc(b, "get_state")).isStreaming, true);
        assert.ok(!sibling.responseClosed && !sibling.socketClosed && !sibling.res.writableEnded);

        async function refused(fields, error) {
          const before = await host.rpc(active, "get_messages");
          const count = requests.length;
          const id = host.command(active, restore, fields);
          const event = await host.next(active, "stdout", true);
          assert.equal(event.id, id);
          assert.equal(event.command, restore);
          assert.equal(event.success, false);
          assert.match(event.error, error);
          assert.deepEqual(await host.rpc(active, "get_messages"), before, "Failed restore mutated history");
          assert.equal(requests.length, count, "Failed restore dispatched provider work");
        }
        await refused({}, /Checkpoint restore failed/);
        await refused({ checkpoint: { ...checkpoint, sessionId: "wrong-session" } }, /Checkpoint session mismatch/);
        await refused({ checkpoint: { ...checkpoint, leafId: "unavailable-entry" } },
          ladder === "L1" ? /Unexpected additional input/ : /Checkpoint entry missing/);
        assert.deepEqual(await host.rpc(active, restore, { checkpoint }), { restored: true });
        assert.deepEqual(await host.rpc(active, "get_messages"), baseline, "Restore did not recover prior history");

        retry = true;
        const retryId = host.command(active, "prompt", { message: attemptPrompt });
        const events = await host.collect(active, new Map([[retryId, "prompt"]]));
        assert.ok(events.some(event => event.message?.stopReason === "stop" &&
          texts([event.message], "assistant")[0] === retryReply));
        assert.equal(requests.length, priorPrompts.length + 2, "Missing or duplicate attempt request");
        assert.ok(!sibling.responseClosed && !sibling.socketClosed);
        answer(sibling.res, siblingReply);
        const siblingEvents = await host.collect(b, new Map());
        assert.ok(siblingEvents.some(event => event.message?.stopReason === "stop" &&
          texts([event.message], "assistant")[0] === siblingReply));
        await Promise.all([host.close(active), host.close(b)]);
        await host.stop();
        console.log("PASS " + label + " SSE/socket cancellation, held sibling success, " +
          (ladder === "L1" ? "same-child" : "fresh-child") +
          " checkpoint restore, clean provider context and invalid checkpoint refusal");
      } finally {
        delete a.serveDegeneration;
        delete b.serveDegeneration;
        // verify.mjs owns process/server cleanup if an assertion fails.
      }
    }
  }
}
