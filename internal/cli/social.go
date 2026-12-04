package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

// 共享相关的 CLI。
// 命令形态刻意保持"动词 + 名词"：thread create / thread add / share thread，
// 和 REST 路径一一对应，看代码就能猜到接口。

// ---------------- thread ----------------

func cmdThread(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: qclip thread list | create <title> | add <thread> <item> | show <thread>")
	}
	c, err := newClient()
	if err != nil {
		return err
	}

	switch args[0] {
	case "list":
		resp, err := c.do(http.MethodGet, "/v1/threads", nil, "")
		if err != nil {
			return err
		}
		var out struct {
			Threads []struct {
				ID        string    `json:"id"`
				Title     string    `json:"title"`
				ItemCount int       `json:"item_count"`
				UpdatedAt time.Time `json:"updated_at"`
			} `json:"threads"`
		}
		if err := decodeOrError(resp, &out); err != nil {
			return err
		}
		if len(out.Threads) == 0 {
			fmt.Println("(没有线程)")
			return nil
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\t条目\t更新\t标题")
		for _, t := range out.Threads {
			fmt.Fprintf(w, "%s\t%d\t%s\t%s\n",
				shortID(t.ID), t.ItemCount, t.UpdatedAt.Local().Format("01-02 15:04"), t.Title)
		}
		return w.Flush()

	case "create":
		if len(args) < 2 {
			return errors.New("usage: qclip thread create <title>")
		}
		body, _ := json.Marshal(map[string]string{"title": strings.Join(args[1:], " ")})
		resp, err := c.do(http.MethodPost, "/v1/threads", bytes.NewReader(body), "application/json")
		if err != nil {
			return err
		}
		var out struct {
			Thread struct{ ID, Title string } `json:"thread"`
		}
		if err := decodeOrError(resp, &out); err != nil {
			return err
		}
		fmt.Printf("%s  %s\n", out.Thread.ID, out.Thread.Title)
		return nil

	case "add":
		if len(args) < 3 {
			return errors.New("usage: qclip thread add <thread> <item>")
		}
		body, _ := json.Marshal(map[string]string{"item_id": args[2]})
		resp, err := c.do(http.MethodPost, "/v1/threads/"+args[1]+"/items", bytes.NewReader(body), "application/json")
		if err != nil {
			return err
		}
		if err := decodeOrError(resp, nil); err != nil {
			return err
		}
		fmt.Println("added")
		return nil

	case "show":
		if len(args) < 2 {
			return errors.New("usage: qclip thread show <thread>")
		}
		resp, err := c.do(http.MethodGet, "/v1/threads/"+args[1], nil, "")
		if err != nil {
			return err
		}
		var out struct {
			Thread struct {
				ID        string `json:"id"`
				Title     string `json:"title"`
				ItemCount int    `json:"item_count"`
			} `json:"thread"`
			Items []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
				Kind  string `json:"kind"`
			} `json:"items"`
			Shared bool `json:"shared"`
		}
		if err := decodeOrError(resp, &out); err != nil {
			return err
		}
		suffix := ""
		if out.Shared {
			suffix = "  (共享给我 · 只读)"
		}
		fmt.Printf("%s  %d 条%s\n", out.Thread.Title, out.Thread.ItemCount, suffix)
		for i, it := range out.Items {
			fmt.Printf("  %2d. [%s] %s  %s\n", i+1, it.Kind, truncate(it.Title, 40), it.ID)
		}
		return nil

	default:
		return fmt.Errorf("unknown thread command %q", args[0])
	}
}

// ---------------- share ----------------

func cmdShare(args []string) error {
	fs := flag.NewFlagSet("share", flag.ExitOnError)
	to := fs.String("to", "", "接收者的 handle")
	live := fs.Bool("live", false, "实时视图（默认是快照）")
	hours := fs.Int("expires-in", 0, "有效期（小时），0 表示不过期")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 2 || *to == "" {
		return errors.New("usage: qclip share <item|thread> <ID> --to <handle> [--live] [--expires-in 24]")
	}
	kind := pos[0]
	if kind != "item" && kind != "thread" {
		return errors.New("第一个参数只能是 item 或 thread")
	}

	c, err := newClient()
	if err != nil {
		return err
	}
	payload := map[string]any{
		"resource_type":  kind,
		"resource_id":    pos[1],
		"grantee_handle": *to,
		"live":           *live,
	}
	if *hours > 0 {
		payload["expires_in_hours"] = *hours
	}
	body, _ := json.Marshal(payload)
	resp, err := c.do(http.MethodPost, "/v1/grants", bytes.NewReader(body), "application/json")
	if err != nil {
		return err
	}
	var out struct {
		Grant struct {
			ID            string `json:"id"`
			GranteeHandle string `json:"grantee_handle"`
			ResourceTitle string `json:"resource_title"`
			Live          bool   `json:"live"`
		} `json:"grant"`
	}
	if err := decodeOrError(resp, &out); err != nil {
		return err
	}
	mode := "快照"
	if out.Grant.Live {
		mode = "实时"
	}
	fmt.Printf("已共享「%s」给 %s（%s）\n撤销：ctx unshare %s\n",
		out.Grant.ResourceTitle, out.Grant.GranteeHandle, mode, out.Grant.ID)
	return nil
}

func cmdUnshare(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: qclip unshare <grant-id>")
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	resp, err := c.do(http.MethodDelete, "/v1/grants/"+args[0], nil, "")
	if err != nil {
		return err
	}
	if err := decodeOrError(resp, nil); err != nil {
		return err
	}
	fmt.Println("已撤销")
	return nil
}

func cmdShared(args []string) error {
	c, err := newClient()
	if err != nil {
		return err
	}
	resp, err := c.do(http.MethodGet, "/v1/shared", nil, "")
	if err != nil {
		return err
	}
	var out struct {
		Shared []struct {
			GrantID       string `json:"grant_id"`
			ResourceType  string `json:"resource_type"`
			ResourceID    string `json:"resource_id"`
			Title         string `json:"title"`
			ItemCount     int    `json:"item_count"`
			GrantorHandle string `json:"grantor_handle"`
			Live          bool   `json:"live"`
		} `json:"shared"`
	}
	if err := decodeOrError(resp, &out); err != nil {
		return err
	}
	if len(out.Shared) == 0 {
		fmt.Println("(没有人共享内容给你)")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "类型\t来源\t条目\t标题\tID")
	for _, s := range out.Shared {
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n",
			s.ResourceType, s.GrantorHandle, s.ItemCount, truncate(s.Title, 30), shortID(s.ResourceID))
	}
	return w.Flush()
}
