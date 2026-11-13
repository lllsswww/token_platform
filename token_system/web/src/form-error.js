// A problem with what the user typed (as opposed to a failed request).
// Pages show it inline above the form, where the field is, and clear it on the
// next submit; request failures go to useToast().error instead.
export class FormError extends Error {
  constructor(message) {
    super(message)
    this.name = 'FormError'
  }
}

// isInputProblem also covers JSON.parse failures on free-text JSON fields.
export function isInputProblem(e) {
  return e instanceof FormError || e instanceof SyntaxError
}
