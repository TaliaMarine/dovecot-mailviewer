import {
  mdiFileDocumentOutline, mdiFileExcelOutline, mdiFileImageOutline, mdiFileMusicOutline, mdiFileOutline, mdiFilePdfBox, mdiFilePowerpointOutline, mdiFolderZipOutline,
} from '@mdi/js'
import type { FileEntry } from './state'

/** The icon of a kind of file. */
export const KIND_ICONS: Record<FileEntry['kind'], string> = {
  image: mdiFileImageOutline,
  pdf: mdiFilePdfBox,
  document: mdiFileDocumentOutline,
  spreadsheet: mdiFileExcelOutline,
  presentation: mdiFilePowerpointOutline,
  archive: mdiFolderZipOutline,
  media: mdiFileMusicOutline,
  other: mdiFileOutline,
}
