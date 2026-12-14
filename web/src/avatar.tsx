import { useState } from 'react'
import type { User } from './api'
import { cls } from './lib'

type Who = Pick<User, 'username' | 'name' | 'firstName' | 'lastName' | 'avatar'>

/** The full name to show, or the username when there is none. */
export function displayName(u: Who) {
  return [u.firstName, u.lastName].filter(Boolean).join(' ') || u.name || u.username
}

/** Up to two letters: first and last name, else the start of the name or username. */
export function initials(u: Who) {
  const first = (s?: string) => (s ? Array.from(s.trim())[0] ?? '' : '')
  const two = first(u.firstName) + first(u.lastName)
  return (two || first(u.name) || first(u.username) || '?').toUpperCase()
}

const sizes = { sm: 'h-7 w-7 text-[12px]', md: 'h-9 w-9 text-[13px]', xl: 'h-14 w-14 text-[18px]', lg: 'h-20 w-20 text-[26px]' }

/** A user's picture, or their initials on a tinted circle. Decorative: the name is always shown next to it. */
export function Avatar({ user, size = 'sm', solid, className }: { user: Who; size?: keyof typeof sizes; solid?: boolean; className?: string }) {
  const [broken, setBroken] = useState('')
  const box = cls('inline-flex shrink-0 items-center justify-center overflow-hidden rounded-full ring-1', sizes[size], className)
  if (user.avatar && broken !== user.avatar) {
    return <img src={user.avatar} alt="" aria-hidden className={cls(box, 'bg-raised object-cover ring-line')} onError={() => setBroken(user.avatar)} />
  }
  return (
    <span className={cls(box, 'font-semibold', solid ? 'bg-primary text-white ring-transparent' : 'bg-primary/15 text-primary-ink ring-primary/30')} aria-hidden>
      {initials(user)}
    </span>
  )
}

/**
 * Cuts the middle square out of a picture and scales it to 256 pixels, in the browser, so only a
 * small file is sent. PNG stays PNG (it may be transparent); everything else becomes JPEG.
 */
export async function squarePicture(file: File, side = 256): Promise<Blob> {
  let bmp: ImageBitmap
  try {
    bmp = await createImageBitmap(file)
  } catch {
    throw new Error('This file is not a picture this browser can open. Use a PNG, JPEG or WebP picture.')
  }
  const s = Math.min(bmp.width, bmp.height)
  const out = Math.min(side, s)
  const canvas = document.createElement('canvas')
  canvas.width = canvas.height = out
  const g = canvas.getContext('2d')!
  g.imageSmoothingQuality = 'high'
  g.drawImage(bmp, (bmp.width - s) / 2, (bmp.height - s) / 2, s, s, 0, 0, out, out)
  bmp.close()
  const type = file.type === 'image/png' ? 'image/png' : 'image/jpeg'
  const blob = await new Promise<Blob | null>((ok) => canvas.toBlob(ok, type, 0.9))
  if (!blob) throw new Error('The picture could not be prepared.')
  return blob
}
