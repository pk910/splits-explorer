import { toast } from 'sonner'

export async function copyToClipboard(
  text: string,
  successMsg?: string,
): Promise<void> {
  await navigator.clipboard.writeText(text)
  if (successMsg) {
    toast.success(successMsg)
  }
}
