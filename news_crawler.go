package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// NewsArticle 新闻文章结构
type NewsArticle struct {
	Title     string    `json:"title"`
	Link      string    `json:"link"`
	Content   string    `json:"content"`
	Source    string    `json:"source"`
	Timestamp time.Time `json:"timestamp"`
}

// NewsCrawler 新闻爬虫结构
type NewsCrawler struct {
	client    *http.Client
	results   []NewsArticle
	seenLinks map[string]bool // 用于去重
	mu        sync.Mutex
}

// NewNewsCrawler 创建新的爬虫实例
func NewNewsCrawler() *NewsCrawler {
	return &NewsCrawler{
		client: &http.Client{
			Timeout: 15 * time.Second, // 增加超时时间
		},
		results:   make([]NewsArticle, 0),
		seenLinks: make(map[string]bool),
	}
}

// Crawl 爬取指定URL的新闻
func (nc *NewsCrawler) Crawl(targetURL string, source string, selectors map[string]string) error {
	// 创建HTTP请求
	req, err := http.NewRequest("GET", targetURL, nil)
	if err != nil {
		return fmt.Errorf("创建请求失败: %v", err)
	}

	// 设置请求头，模拟浏览器
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/webp,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Referer", targetURL)

	// 发送请求
	resp, err := nc.client.Do(req)
	if err != nil {
		return fmt.Errorf("请求失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP状态码错误: %d", resp.StatusCode)
	}

	// 解析HTML
	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return fmt.Errorf("解析HTML失败: %v", err)
	}

	// 解析基础URL
	baseURL, err := url.Parse(targetURL)
	if err != nil {
		return fmt.Errorf("解析URL失败: %v", err)
	}

	// 尝试多个选择器策略
	itemSelectors := []string{selectors["item"]}
	// 如果主选择器找不到内容，尝试通用选择器
	if selectors["fallback_item"] != "" {
		itemSelectors = append(itemSelectors, selectors["fallback_item"])
	}
	// 添加更多通用选择器作为后备
	itemSelectors = append(itemSelectors, "a[href*='news']", "a[href*='article']", ".news-list a", ".news-item a")

	var foundCount int
	var triedSelectors []string

	for _, itemSel := range itemSelectors {
		if itemSel == "" {
			continue
		}

		count := doc.Find(itemSel).Length()
		triedSelectors = append(triedSelectors, fmt.Sprintf("%s(%d)", itemSel, count))

		if count > 0 {
			log.Printf("[%s] 尝试选择器 '%s' 找到 %d 个元素", source, itemSel, count)

			var selectorFoundCount int
			doc.Find(itemSel).Each(func(i int, s *goquery.Selection) {
				// 尝试多种方式提取标题和链接
				var title string
				var link string

				// 方法1: 使用指定的标题选择器
				if titleSel := selectors["title"]; titleSel != "" {
					title = strings.TrimSpace(s.Find(titleSel).First().Text())
				}

				// 方法2: 如果标题选择器没找到，尝试从链接元素获取
				if title == "" {
					linkElem := s.Find("a").First()
					title = strings.TrimSpace(linkElem.Text())
					if link == "" {
						link, _ = linkElem.Attr("href")
					}
				}

				// 方法3: 直接从当前元素获取链接
				if link == "" {
					if selectors["link"] != "" {
						link, _ = s.Find(selectors["link"]).First().Attr("href")
					}
					// 如果还是没找到，尝试当前元素本身
					if link == "" {
						link, _ = s.Attr("href")
					}
					// 最后尝试查找任何链接
					if link == "" {
						link, _ = s.Find("a").First().Attr("href")
					}
				}

				// 方法4: 从链接文本获取标题（如果还没有标题）
				if title == "" && link != "" {
					title = strings.TrimSpace(s.Text())
					// 如果还是没有，尝试从父元素获取
					if title == "" {
						title = strings.TrimSpace(s.Parent().Text())
					}
				}

				// 清理标题（移除多余空白）
				title = strings.Join(strings.Fields(title), " ")

				// 处理相对链接
				if link != "" {
					linkURL, err := url.Parse(link)
					if err == nil {
						link = baseURL.ResolveReference(linkURL).String()
					}
				}

				// 获取内容摘要（如果选择器存在）
				content := ""
				if contentSel := selectors["content"]; contentSel != "" {
					content = strings.TrimSpace(s.Find(contentSel).First().Text())
				}

				// 验证数据有效性
				if title != "" && link != "" && len(title) > 3 {
					// 过滤掉明显不是新闻链接的内容
					linkLower := strings.ToLower(link)
					// 排除JavaScript链接和纯锚点链接（以#开头）
					if !strings.HasPrefix(linkLower, "javascript:") &&
						!strings.HasPrefix(link, "#") &&
						len(link) > 10 {

						// 去重检查
						nc.mu.Lock()
						if nc.seenLinks[link] {
							nc.mu.Unlock()
							return
						}
						nc.seenLinks[link] = true
						nc.mu.Unlock()

						article := NewsArticle{
							Title:     title,
							Link:      link,
							Content:   content,
							Source:    source,
							Timestamp: time.Now(),
						}

						nc.mu.Lock()
						nc.results = append(nc.results, article)
						nc.mu.Unlock()
						foundCount++
						selectorFoundCount++
					}
				}
			})

			log.Printf("[%s] 选择器 '%s' 成功提取 %d 条有效新闻", source, itemSel, selectorFoundCount)

			// 如果这个选择器找到了足够的新闻（至少5条），就停止尝试其他选择器
			if selectorFoundCount >= 5 {
				break
			}
		}
	}

	log.Printf("[%s] 尝试的选择器: %v", source, triedSelectors)

	if foundCount == 0 {
		log.Printf("[%s] 警告: 未能找到任何新闻", source)
		// 不返回错误，让程序继续运行其他新闻源
		return nil
	}

	log.Printf("[%s] 成功提取 %d 条新闻", source, foundCount)
	return nil
}

// CrawlNews163 爬取网易新闻
func (nc *NewsCrawler) CrawlNews163() error {
	// 使用更通用的选择器，尝试多个可能的新闻列表页面
	targetURL := "https://news.163.com/"
	selectors := map[string]string{
		"item":          "a[href*='news.163.com']",
		"fallback_item": ".news_item, .news-item, article, .item",
		"title":         "",
		"link":          "",
		"content":       "",
	}
	return nc.Crawl(targetURL, "网易新闻", selectors)
}

// CrawlSinaNews 爬取新浪新闻
func (nc *NewsCrawler) CrawlSinaNews() error {
	targetURL := "https://news.sina.com.cn/"
	selectors := map[string]string{
		"item":          "a[href*='news.sina.com.cn']",
		"fallback_item": ".news-item, .news-1, article, .item",
		"title":         "",
		"link":          "",
		"content":       "",
	}
	return nc.Crawl(targetURL, "新浪新闻", selectors)
}

// CrawlXinhuaNews 爬取新华网新闻（通常结构更简单）
func (nc *NewsCrawler) CrawlXinhuaNews() error {
	targetURL := "http://www.xinhuanet.com/"
	selectors := map[string]string{
		"item":          "a[href*='xinhuanet.com/news']",
		"fallback_item": ".news-item, .item, li a",
		"title":         "",
		"link":          "",
		"content":       "",
	}
	return nc.Crawl(targetURL, "新华网", selectors)
}

// CrawlPeopleNews 爬取人民网新闻
func (nc *NewsCrawler) CrawlPeopleNews() error {
	targetURL := "http://www.people.com.cn/"
	selectors := map[string]string{
		"item":          "a[href*='people.com.cn']",
		"fallback_item": ".news-item, .item, article a",
		"title":         "",
		"link":          "",
		"content":       "",
	}
	return nc.Crawl(targetURL, "人民网", selectors)
}

// CrawlCustomURL 爬取自定义URL（用于测试）
func (nc *NewsCrawler) CrawlCustomURL(targetURL string, source string) error {
	// 通用的新闻选择器（需要根据实际网站调整）
	selectors := map[string]string{
		"item":    "article, .news-item, .post, .entry",
		"title":   "h1 a, h2 a, h3 a, .title a, a",
		"link":    "a",
		"content": ".summary, .excerpt, .content",
	}
	return nc.Crawl(targetURL, source, selectors)
}

// SaveToJSON 保存结果到JSON文件
func (nc *NewsCrawler) SaveToJSON(filename string) error {
	nc.mu.Lock()
	defer nc.mu.Unlock()

	file, err := os.Create(filename)
	if err != nil {
		return fmt.Errorf("创建文件失败: %v", err)
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(nc.results); err != nil {
		return fmt.Errorf("写入JSON失败: %v", err)
	}

	return nil
}

// GetResults 获取爬取结果
func (nc *NewsCrawler) GetResults() []NewsArticle {
	nc.mu.Lock()
	defer nc.mu.Unlock()
	return nc.results
}

// CrawlWithRetry 带重试机制的爬取
func (nc *NewsCrawler) CrawlWithRetry(targetURL string, source string, selectors map[string]string, maxRetries int) error {
	var lastErr error
	for i := 0; i < maxRetries; i++ {
		if err := nc.Crawl(targetURL, source, selectors); err == nil {
			return nil
		} else {
			lastErr = err
			time.Sleep(time.Duration(i+1) * time.Second)
		}
	}
	return fmt.Errorf("重试%d次后仍失败: %v", maxRetries, lastErr)
}

func main() {
	fmt.Println("=== 新闻爬虫程序启动 ===")

	crawler := NewNewsCrawler()

	// 使用goroutine并发爬取多个新闻源
	var wg sync.WaitGroup

	// 爬取网易新闻
	wg.Add(1)
	go func() {
		defer wg.Done()
		fmt.Println("正在爬取网易新闻...")
		if err := crawler.CrawlNews163(); err != nil {
			log.Printf("爬取网易新闻失败: %v\n", err)
		}
	}()

	// 爬取新浪新闻
	wg.Add(1)
	go func() {
		defer wg.Done()
		fmt.Println("正在爬取新浪新闻...")
		if err := crawler.CrawlSinaNews(); err != nil {
			log.Printf("爬取新浪新闻失败: %v\n", err)
		}
	}()

	// 爬取新华网
	wg.Add(1)
	go func() {
		defer wg.Done()
		fmt.Println("正在爬取新华网...")
		if err := crawler.CrawlXinhuaNews(); err != nil {
			log.Printf("爬取新华网失败: %v\n", err)
		}
	}()

	// 爬取人民网
	wg.Add(1)
	go func() {
		defer wg.Done()
		fmt.Println("正在爬取人民网...")
		if err := crawler.CrawlPeopleNews(); err != nil {
			log.Printf("爬取人民网失败: %v\n", err)
		}
	}()

	// 等待所有爬取任务完成
	wg.Wait()

	// 显示结果
	results := crawler.GetResults()
	fmt.Printf("\n总共爬取到 %d 条新闻\n\n", len(results))

	if len(results) == 0 {
		fmt.Println("未找到任何新闻，可能的原因：")
		fmt.Println("1. 网站结构发生变化，选择器需要更新")
		fmt.Println("2. 网站使用了JavaScript动态加载内容（需要浏览器引擎）")
		fmt.Println("3. 网络连接问题或网站访问限制")
		fmt.Println("\n建议：")
		fmt.Println("- 检查日志中的选择器匹配信息")
		fmt.Println("- 尝试使用浏览器开发者工具查看实际HTML结构")
		fmt.Println("- 考虑使用支持JavaScript的爬虫工具（如Puppeteer、Selenium）")
	} else {
		// 显示前10条新闻
		maxDisplay := 10
		if len(results) < maxDisplay {
			maxDisplay = len(results)
		}

		for i := 0; i < maxDisplay; i++ {
			fmt.Printf("【%s】\n", results[i].Source)
			fmt.Printf("标题: %s\n", results[i].Title)
			fmt.Printf("链接: %s\n", results[i].Link)
			if results[i].Content != "" {
				content := results[i].Content
				if len(content) > 100 {
					content = content[:100] + "..."
				}
				fmt.Printf("摘要: %s\n", content)
			}
			fmt.Println(strings.Repeat("-", 80))
		}
	}

	// 保存到JSON文件
	if len(results) > 0 {
		filename := fmt.Sprintf("news_%s.json", time.Now().Format("20060102_150405"))
		if err := crawler.SaveToJSON(filename); err != nil {
			log.Printf("保存文件失败: %v\n", err)
		} else {
			fmt.Printf("\n结果已保存到: %s\n", filename)
		}
	}

	fmt.Println("\n=== 新闻爬虫程序结束 ===")
}
