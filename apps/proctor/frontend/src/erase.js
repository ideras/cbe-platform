// Erasing a finished workspace exam's student work: what the dialog asks the proctor to type and what it counts.

const tidy = text => text.trim().replace(/\s+/g, ' ').toLowerCase();

/** Whether what was typed is the exam's name. Case and runs of spaces do not count. */
export const nameMatches = (typed, name) => tidy(typed) === tidy(name);

/** "1 student", "15 students". */
export const counted = (n, noun) => `${n.toLocaleString()} ${noun}${n === 1 ? '' : 's'}`;

/** Whether the server would refuse to erase: the exam is published, or a student, a grading or a workspace is not finished. */
export const eraseBlocked = preview => preview.published || preview.working > 0 || preview.grading > 0 || preview.unsaved > 0;
