import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { FileUp, Loader2, Sparkles, Trash2 } from "lucide-react"
import { Button } from "@/components/ui/button"
import { Badge } from "@/components/ui/badge"
import { toast } from "@/lib/notify"
import { useAuth } from "@/lib/auth-context"
import { profileAPI, type BusinessDocument } from "@/features/profiles/profile-client"

function statusBadge(status: BusinessDocument["extraction_status"]) {
  if (status === "extracted") return <Badge className="text-[10px]">Extracted</Badge>
  if (status === "failed") return <Badge variant="destructive" className="text-[10px]">Failed</Badge>
  return <Badge variant="outline" className="text-[10px]">Pending</Badge>
}

export function BusinessDocumentUpload({
  website,
  profileId,
  onExtracted,
}: {
  website?: string
  profileId?: string
  onExtracted: () => void
}) {
  const { activeWorkspaceId } = useAuth()
  const qc = useQueryClient()
  const qKey = ["business-documents", activeWorkspaceId]

  const docsQ = useQuery({
    queryKey: qKey,
    queryFn: ({ signal }) => profileAPI.listDocuments(signal),
    enabled: !!activeWorkspaceId,
  })

  const upload = useMutation({
    mutationFn: async (file: File) =>
      profileAPI.uploadDocument(file, profileId ? { business_profile_id: profileId } : undefined),
    onSuccess: () => {
      toast.success("Document uploaded")
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const extract = useMutation({
    mutationFn: (id: string) => profileAPI.extractDocument(id),
    onSuccess: res => {
      if (res.error) toast.error(res.error)
      else toast.success("Extracted into draft products — review and save")
      void qc.invalidateQueries({ queryKey: qKey })
      onExtracted()
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const extractSite = useMutation({
    mutationFn: () => profileAPI.extractWebsite(website || ""),
    onSuccess: () => {
      toast.success("Website products merged into draft — review and save")
      onExtracted()
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const remove = useMutation({
    mutationFn: (id: string) => profileAPI.deleteDocument(id),
    onSuccess: () => {
      toast.success("Document deleted")
      void qc.invalidateQueries({ queryKey: qKey })
    },
    onError: (e: Error) => toast.error(e.message),
  })

  return (
    <div className="space-y-3">
      <div>
        <h3 className="text-sm font-medium">Business documents</h3>
        <p className="text-xs text-muted-foreground">
          Upload PDF, DOCX, Markdown, or TXT (max 10 MiB). Extraction is reviewed in the draft — never auto-approved.
        </p>
      </div>

      <div className="flex flex-wrap gap-2">
        <label className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md border border-border px-3 text-sm hover:bg-muted">
          <input
            type="file"
            className="hidden"
            accept=".pdf,.md,.txt,.docx,.markdown"
            disabled={upload.isPending}
            onChange={e => {
              const f = e.target.files?.[0]
              e.target.value = ""
              if (f) upload.mutate(f)
            }}
          />
          {upload.isPending ? <Loader2 className="size-3.5 animate-spin" /> : <FileUp className="size-3.5" />}
          Upload document
        </label>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={extractSite.isPending || !website?.trim()}
          onClick={() => extractSite.mutate()}
        >
          {extractSite.isPending ? <Loader2 className="animate-spin" /> : <Sparkles />}
          Extract from website
        </Button>
      </div>

      <div className="space-y-2">
        {(docsQ.data?.documents ?? []).map(doc => (
          <div
            key={doc.id}
            className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border px-3 py-2"
          >
            <div className="min-w-0">
              <div className="truncate text-sm">{doc.filename}</div>
              <div className="text-[11px] text-muted-foreground">
                {(doc.byte_size / 1024).toFixed(1)} KiB · {doc.content_type || "file"}
              </div>
            </div>
            <div className="flex items-center gap-2">
              {statusBadge(doc.extraction_status)}
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={extract.isPending}
                onClick={() => extract.mutate(doc.id)}
              >
                Extract
              </Button>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={remove.isPending}
                onClick={() => remove.mutate(doc.id)}
              >
                <Trash2 className="size-3.5" />
              </Button>
            </div>
          </div>
        ))}
        {!docsQ.isLoading && (docsQ.data?.documents?.length ?? 0) === 0 && (
          <p className="text-xs text-muted-foreground">No documents uploaded yet.</p>
        )}
      </div>
    </div>
  )
}
