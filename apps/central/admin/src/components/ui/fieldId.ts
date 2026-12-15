import { useId } from 'react'

/**
 * The id a field's label points at: the one given, or one unique to this field. An id made from the
 * label's text would repeat when two fields share a label and change with the language.
 */
export function useFieldId(id?: string): string {
  const generated = useId()
  return id || generated
}
