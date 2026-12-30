import { useEffect, useRef } from 'react';

const FOCUSABLE = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]',
]
  .map((selector) => `${selector}:not([tabindex="-1"])`)
  .join(', ');

/**
 * Makes a dialog behave like one for keyboard users: focus moves inside when it opens, Tab stays
 * within it, Escape closes it, and focus returns to whatever opened it.
 */
export function useDialog<T extends HTMLElement>(isOpen: boolean, onClose: () => void) {
  const ref = useRef<T>(null);
  // Read through a ref: a caller passing a new function on every render must not re-run the
  // effect, which would pull focus away from what the user is typing in
  const close = useRef(onClose);
  close.current = onClose;

  useEffect(() => {
    if (!isOpen) return;
    const opener = document.activeElement as HTMLElement | null;
    const first = ref.current?.querySelector<HTMLElement>(FOCUSABLE);
    first?.focus();

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.stopPropagation();
        close.current();
        return;
      }
      if (event.key !== 'Tab' || !ref.current) return;
      const focusable = Array.from(ref.current.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
        (el) => el.getAttribute('aria-hidden') !== 'true' && !el.hasAttribute('hidden'),
      );
      if (focusable.length === 0) {
        // Every control is disabled while a request runs: hold focus on the dialog itself
        event.preventDefault();
        ref.current.tabIndex = -1;
        ref.current.focus();
        return;
      }
      const edge = event.shiftKey ? focusable[0] : focusable[focusable.length - 1];
      const active = document.activeElement;
      if (active === edge || active === ref.current || !ref.current.contains(active)) {
        event.preventDefault();
        (event.shiftKey ? focusable[focusable.length - 1] : focusable[0]).focus();
      }
    };

    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.removeEventListener('keydown', onKeyDown, true);
      opener?.focus?.();
    };
  }, [isOpen]);

  return ref;
}
