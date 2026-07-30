import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { RateLimitError } from "@/lib/api"
import { LoginForm } from "./login-form"

const GENERIC = "Incorrect credentials, or account not permitted."

function fill() {
  fireEvent.change(screen.getByPlaceholderText("Username"), { target: { value: "alice" } })
  fireEvent.change(screen.getByPlaceholderText("Password"), { target: { value: "pw" } })
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }))
}

describe("LoginForm", () => {
  const testCases = [
    {
      given: "valid credentials",
      when: "the form is submitted",
      then: "the user is passed on and no error shows",
      outcome: () => Promise.resolve(true),
      message: null,
      disabled: false,
    },
    {
      given: "credentials the server refuses (401)",
      when: "the form is submitted",
      then: "the generic error shows",
      outcome: () => Promise.resolve(false),
      message: GENERIC,
      disabled: false,
    },
    {
      given: "a throttled login (429, 30 s)",
      when: "the form is submitted",
      then: "the countdown shows and submit is disabled",
      outcome: () => Promise.reject(new RateLimitError(30)),
      message: "Too many attempts. Try again in 30 s.",
      disabled: true,
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ outcome, message, disabled }) => {
    const onSubmit = vi.fn(outcome)
    render(<LoginForm onSubmit={onSubmit} />)
    fill()
    await waitFor(() => expect(onSubmit).toHaveBeenCalledWith("alice", "pw", true))
    if (message) {
      await screen.findByText(message)
    } else {
      await waitFor(() => expect((screen.getByRole("button", { name: "Sign in" }) as HTMLButtonElement).disabled).toBe(false))
      expect(screen.queryByText(GENERIC)).toBeNull()
    }
    const submit = screen.getByRole("button", { name: /Sign in/ })
    expect((submit as HTMLButtonElement).disabled).toBe(disabled)
  })

  const screenCases = [
    {
      given: "the login screen",
      when: "it renders",
      then: "it shows no NAS subtitle, no account helper, and keeps the 30-day option",
      clicks: 0,
      type: "password",
      toggle: "Show password",
    },
    {
      given: "a typed password",
      when: "the eye toggle is pressed once",
      then: "the password is shown and the toggle offers to hide it",
      clicks: 1,
      type: "text",
      toggle: "Hide password",
    },
    {
      given: "a shown password",
      when: "the eye toggle is pressed again",
      then: "the password is hidden again",
      clicks: 2,
      type: "password",
      toggle: "Show password",
    },
  ]
  it.each(screenCases)("GIVEN $given: WHEN $when -> THEN $then", ({ clicks, type, toggle }) => {
    render(<LoginForm onSubmit={vi.fn(async () => true)} />)
    expect(screen.queryByText(/NAS/)).toBeNull()
    expect(screen.queryByText(/cortex group/)).toBeNull()
    expect(screen.getByLabelText("Keep me signed in for 30 days")).toBeTruthy()
    for (let i = 0; i < clicks; i++) {
      fireEvent.click(screen.getByRole("button", { name: /password$/ }))
    }
    expect((screen.getByLabelText("Password") as HTMLInputElement).type).toBe(type)
    const button = screen.getByRole("button", { name: toggle })
    expect(button.getAttribute("aria-pressed")).toBe(String(type === "text"))
  })

  const backgroundCases = [
    {
      given: "the login screen",
      when: "it renders",
      then: "the synapse canvas sits behind the card, hidden from assistive tech",
      ariaHidden: "true",
    },
  ]
  it.each(backgroundCases)("GIVEN $given: WHEN $when -> THEN $then", ({ ariaHidden }) => {
    const { container } = render(<LoginForm onSubmit={vi.fn(async () => true)} />)
    const canvas = container.querySelector("canvas")
    expect(canvas).not.toBeNull()
    expect(canvas?.getAttribute("aria-hidden")).toBe(ariaHidden)
    expect(container.firstElementChild?.firstElementChild).toBe(canvas)
  })
})
