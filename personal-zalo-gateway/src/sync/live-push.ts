import { logger } from '../logger.js';
import { CQAImportError, sendImportBatch } from './cqa-client.js';
import type { AccountSyncBatch } from '../types.js';

const gatherMs = 400;
const pauseAfterFailureMs = 30_000;
const maxWaiting = 200;

interface AccountQueue {
  waiting: AccountSyncBatch[];
  sending: boolean;
  timer?: NodeJS.Timeout;
  pausedUntil: number;
}

// Brings each new message to CQA at once, for people who read the chats there.
// It is a copy only: nothing is marked as synced, so the scheduled import still
// brings every message, and CQA keeps one of the two. A copy that fails is
// dropped. It never reads the store, which is one large file the bot needs too.
export class LivePush {
  private readonly queues = new Map<string, AccountQueue>();
  private stopped = false;

  constructor(private readonly timeoutMs: number) {}

  add(batch: AccountSyncBatch): void {
    const { account } = batch;
    if (this.stopped || account.syncBlockedReason || !(account.accountExternalId || account.zaloUid)) return;
    let queue = this.queues.get(account.id);
    if (!queue) this.queues.set(account.id, queue = { waiting: [], sending: false, pausedUntil: 0 });
    if (Date.now() < queue.pausedUntil || queue.waiting.length >= maxWaiting) return;
    queue.waiting.push(batch);
    this.schedule(queue);
  }

  stop(): void {
    this.stopped = true;
    for (const queue of this.queues.values()) clearTimeout(queue.timer);
    this.queues.clear();
  }

  private schedule(queue: AccountQueue): void {
    if (queue.timer || queue.sending || this.stopped) return;
    queue.timer = setTimeout(() => {
      queue.timer = undefined;
      void this.flush(queue);
    }, gatherMs);
    queue.timer.unref();
  }

  private async flush(queue: AccountQueue): Promise<void> {
    queue.sending = true;
    const batches = queue.waiting.splice(0);
    try {
      // The newest batch has the account as it is now.
      await sendImportBatch({ account: batches.at(-1)!.account, conversations: joined(batches) }, this.timeoutMs, true);
    } catch (error) {
      queue.waiting = [];
      queue.pausedUntil = Date.now() + pauseAfterFailureMs;
      const code = error instanceof CQAImportError ? error.code : 'network';
      logger.warn(`[live] account=${batches[0].account.id} ${code}: the scheduled import brings these messages`);
    } finally {
      queue.sending = false;
      if (queue.waiting.length > 0) this.schedule(queue);
    }
  }
}

// CQA takes one entry per conversation.
function joined(batches: AccountSyncBatch[]): AccountSyncBatch['conversations'] {
  const conversations = new Map<string, AccountSyncBatch['conversations'][number]>();
  for (const { conversations: [next] } of batches) {
    const seen = conversations.get(next.threadKey);
    if (!seen) {
      conversations.set(next.threadKey, next);
      continue;
    }
    const last = [seen.conversation.last_message_at, next.conversation.last_message_at].sort().at(-1)!;
    conversations.set(next.threadKey, {
      ...next, conversation: { ...next.conversation, last_message_at: last }, messages: [...seen.messages, ...next.messages],
    });
  }
  return [...conversations.values()];
}
