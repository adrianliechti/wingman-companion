import assert from 'node:assert/strict';
import test from 'node:test';
import { chatError, checkImage, failedTurn, messageDraft, readImage, removeImages } from '../src/chatAttachments.ts';

const url = 'data:image/png;base64,AA==';
const image = { type: 'image', source: { type: 'url', value: url } };
const text = (content) => ({ type: 'text', content });
const question = { id: 'q', role: 'user', parts: [image, text('Explain this')] };
const answer = { id: 'a', role: 'assistant', parts: [text('An answer')] };
const duplicate = { id: 'q2', role: 'user', parts: [image, text('Compare'), image] };

test('removing an individual image targets its message and part, even for duplicate files', () => {
  const history = [question, answer, duplicate];
  const updated = removeImages(history, { id: 'q2', part: 0 });
  assert.deepEqual(updated, [question, answer, { ...duplicate, parts: [text('Compare'), image] }]);
  assert.equal(duplicate.parts.length, 3);
  assert.deepEqual(removeImages(history, { id: 'q2', part: 1 }), history);
  assert.deepEqual(removeImages(history, { id: 'absent', part: 0 }), history);
});

test('clearing input images preserves text, order, answers and generated output', () => {
  const generated = { id: 'a2', role: 'assistant', parts: [image] };
  const updated = removeImages([question, answer, duplicate, generated]);
  assert.deepEqual(updated, [
    { ...question, parts: [text('Explain this')] }, answer,
    { ...duplicate, parts: [text('Compare')] }, generated,
  ]);
});

test('image-only turns are dropped when unanswered and retain a marker when answered', () => {
  for (const parts of [[image], [text(' '), image], [image, image]]) {
    const prompt = { ...question, parts };
    assert.deepEqual(removeImages([prompt]), []);
    assert.deepEqual(removeImages([prompt, answer]), [{ ...prompt, parts: [text('[Image removed]')] }, answer]);
  }
});

test('an unanswered prompt stays out of follow-ups and is available for an explicit retry', () => {
  const blank = { ...answer, parts: [text(''), { type: 'thinking', content: ' ' }] };
  for (const tail of [[], [blank]]) {
    const turn = failedTurn([question, answer, duplicate, ...tail]);
    assert.deepEqual(turn.history, [question, answer]);
    assert.deepEqual(turn.message, duplicate);
    assert.deepEqual(messageDraft(turn.message), {
      text: 'Compare', attachments: [{ name: 'Attachment 1', url }, { name: 'Attachment 2', url }],
    });
    const [edited] = removeImages([turn.message]);
    assert.deepEqual(messageDraft(edited), { text: 'Compare', attachments: [] });
  }
  assert.equal(failedTurn([question, answer]), undefined);
  assert.equal(failedTurn([question, { ...answer, parts: [{ type: 'thinking', content: 'Partial' }] }]), undefined);
  assert.equal(failedTurn([]), undefined);
});

test('editing an inline image keeps its original MIME type', () => {
  const data = { type: 'image', source: { type: 'data', mimeType: 'image/jpeg', value: 'AQ==' } };
  assert.equal(messageDraft({ ...question, parts: [data] }).attachments[0].url, 'data:image/jpeg;base64,AQ==');
});

test('chat errors keep useful provider details without echoing image contents', () => {
  assert.match(chatError(new Error('413 Request too large')), /Remove an image/);
  assert.equal(chatError(new Error('400 Model cannot read ' + url)), 'Model cannot read [image]');
  assert(chatError(new Error('x'.repeat(5000))).length < 510);
});

test('invalid files and unreadable or empty images fail before they can replace an attachment', async () => {
  await assert.rejects(readImage(new File(['bad'], 'note.txt', { type: 'text/plain' })), /PNG, JPEG or GIF/);
  const original = globalThis.Image;
  try {
    globalThis.Image = class {
      naturalWidth = 1;
      naturalHeight = 1;
      async decode() {
        if (this.src === 'broken') throw new Error('Bad data');
        if (this.src === 'empty') this.naturalWidth = 0;
      }
    };
    await checkImage(url, 'valid');
    await assert.rejects(checkImage('broken', 'the screenshot'), /Could not open the screenshot/);
    await assert.rejects(checkImage('empty', 'picture.png'), /Could not open picture.png/);
  } finally {
    if (original) globalThis.Image = original;
    else delete globalThis.Image;
  }
});
